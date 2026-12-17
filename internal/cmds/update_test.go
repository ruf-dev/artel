package cmds

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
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
