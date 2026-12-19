package cmds

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVersionNewer(t *testing.T) {
	t.Parallel()

	cases := []struct {
		tag, current string
		want         bool
	}{
		{"v0.3.0", "v0.2.1", true},
		{"v0.2.1", "v0.2.1", false},
		{"v0.2.0", "v0.2.1", false},
		{"v1.0.0", "v0.9.9", true},
		{"v0.2.10", "v0.2.9", true},
		{"v0.3", "v0.2.1", true},
		{"dev", "v0.2.1", false},
		{"v0.2.1", "dev", false},
		{"garbage", "v0.2.1", false},
	}
	for _, c := range cases {
		if got := versionNewer(c.tag, c.current); got != c.want {
			t.Errorf("versionNewer(%q, %q) = %v, want %v", c.tag, c.current, got, c.want)
		}
	}
}

func TestExtractBinary(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	payload := []byte("#!/bin/sh\necho artel")
	if err := tw.WriteHeader(&tar.Header{Name: "artel", Mode: 0o755, Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	zr, err := gzip.NewReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	got, err := extractBinary(tar.NewReader(zr))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Errorf("got %q, want %q", got, payload)
	}
}

func TestExtractBinaryMissing(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "README.md", Mode: 0o644, Size: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	zr, err := gzip.NewReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extractBinary(tar.NewReader(zr)); err == nil {
		t.Fatal("expected error for archive without artel binary")
	}
}

func TestFetchLatestReleaseBypassesFreshCache(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	cached := updateCache{CheckedAt: time.Now(), Latest: "v0.3.0", URL: "https://example.com/v0.3.0"}
	raw, _ := json.Marshal(cached)
	cachePath := filepath.Join(tmpHome, ".artel", "update_check.json")
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.4.1", "html_url": "https://example.com/v0.4.1"})
	}))
	defer server.Close()

	origAPI := releasesAPI
	releasesAPI = server.URL
	t.Cleanup(func() { releasesAPI = origAPI })

	if got := latestRelease(); got.Latest != "v0.3.0" {
		t.Fatalf("cached latestRelease should return v0.3.0, got %s", got.Latest)
	}
	got, err := fetchLatestRelease()
	if err != nil {
		t.Fatalf("fetchLatestRelease: %v", err)
	}
	if got.Latest != "v0.4.1" {
		t.Fatalf("fetchLatestRelease = %s, want v0.4.1 despite fresh cache", got.Latest)
	}
	saved, _ := os.ReadFile(cachePath)
	if !strings.Contains(string(saved), "v0.4.1") {
		t.Fatalf("cache not refreshed: %s", saved)
	}
}
