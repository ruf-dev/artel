package browserhub

import (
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
