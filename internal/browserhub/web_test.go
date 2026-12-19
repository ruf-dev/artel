package browserhub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestHubPagesRender(t *testing.T) {
	t.Setenv("ARTEL_HUB_FILE", filepath.Join(t.TempDir(), "browsers.json"))
	h := NewHandler()

	for _, path := range []string{"/", "/services", "/browsers"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: status %d, body %s", path, rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if path != "/browsers" {
			if strings.Count(body, `class="banner-card"`) != 1 || !strings.Contains(body, `href="/browsers"`) {
				t.Errorf("GET %s should show one Browsers banner linking to /browsers", path)
			}
		}
	}
}

func TestBrowserDetailVncRendering(t *testing.T) {
	base := Browser{
		ContainerId:   "abc123",
		ContainerName: "firefox-test",
		ShortId:       "abc123",
		State:         "running",
		IsRunning:     true,
		Name:          "Test Browser",
	}

	withVnc := base
	withVnc.VncPort = "5900"
	withVnc.VncUrl = "vnc://127.0.0.1:5900"
	rec := httptest.NewRecorder()
	renderBrowserDetail(rec, withVnc, false, true, "")
	body := rec.Body.String()
	for _, want := range []string{`href="/browsers/abc123/open-remote"`, "Open remote control", `href="vnc://127.0.0.1:5900"`, "Remote control opened"} {
		if !strings.Contains(body, want) {
			t.Errorf("settings page with VNC missing %q", want)
		}
	}

	rec = httptest.NewRecorder()
	renderBrowserDetail(rec, base, false, false, "")
	body = rec.Body.String()
	if strings.Contains(body, `href="/browsers/abc123/open-remote"`) {
		t.Error("settings page without VNC must not link to active /open-remote")
	}
	if !strings.Contains(body, "VNC port 5900 is not published on this container") {
		t.Error("settings page without VNC missing disabled note")
	}
}

func TestOpenRemoteRedirectsForUnknownOrUnpublished(t *testing.T) {
	t.Setenv("ARTEL_HUB_FILE", filepath.Join(t.TempDir(), "browsers.json"))
	h := NewHandler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/browsers/does-not-exist-999/open-remote", nil))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect, got %d", rec.Code)
	}
}

func TestVncPasswordEndpoint(t *testing.T) {
	orig := loadVncPassword
	t.Cleanup(func() { loadVncPassword = orig })
	t.Setenv("ARTEL_HUB_FILE", filepath.Join(t.TempDir(), "browsers.json"))
	h := NewHandler()

	loadVncPassword = func(_ context.Context, _ string) (string, error) {
		return "s3cret-pass\r\n", nil
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/browsers/abc123/vnc-password", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if payload["password"] != "s3cret-pass" {
		t.Errorf("expected trimmed password, got %q", payload["password"])
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("unexpected Content-Type %q", rec.Header().Get("Content-Type"))
	}

	loadVncPassword = func(_ context.Context, _ string) (string, error) {
		return "", errors.New("no such file")
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/browsers/abc123/vnc-password", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil || payload["error"] == "" {
		t.Errorf("expected error JSON, got %q (err=%v)", rec.Body.String(), err)
	}
}
