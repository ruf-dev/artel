package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestServerKeyNormalizesURL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"artel-spb.redsock.ru", "artel-spb.redsock.ru"},
		{"https://artel-spb.redsock.ru", "artel-spb.redsock.ru"},
		{"https://artel-spb.redsock.ru/", "artel-spb.redsock.ru"},
		{"http://127.0.0.1:8080/", "127.0.0.1:8080"},
	} {
		if got := ServerKey(tc.in); got != tc.want {
			t.Errorf("ServerKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestResolveSetDefaultAndHarness(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	s := &Settings{Servers: map[string]Server{
		"artel-spb.redsock.ru": {URL: "https://artel-spb.redsock.ru", Token: "t1"},
		"artel-dev.redsock.ru": {URL: "https://artel-dev.redsock.ru", Token: "t2"},
	}}
	if err := s.SetDefault("https://artel-spb.redsock.ru/"); err != nil {
		t.Fatalf("SetDefault by URL: %v", err)
	}
	if err := s.SetHarness("artel-spb.redsock.ru", "slim"); err != nil {
		t.Fatalf("SetHarness: %v", err)
	}
	if err := s.SetHarness("https://artel-dev.redsock.ru", "home"); err != nil {
		t.Fatalf("SetHarness second server: %v", err)
	}
	if err := s.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	info, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".artel", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("settings mode = %v, want 0600", info.Mode().Perm())
	}

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.DefaultServer != "artel-spb.redsock.ru" {
		t.Errorf("DefaultServer = %q", loaded.DefaultServer)
	}
	for _, ref := range []string{"", "artel-spb.redsock.ru", "https://artel-spb.redsock.ru"} {
		srv, err := loaded.Resolve(ref)
		if err != nil {
			t.Fatalf("Resolve(%q): %v", ref, err)
		}
		if srv.Harness != "slim" {
			t.Errorf("Resolve(%q).Harness = %q, want slim", ref, srv.Harness)
		}
	}
	dev, err := loaded.Resolve("artel-dev.redsock.ru")
	if err != nil || dev.Harness != "home" {
		t.Errorf("second server harness = %q, err = %v", dev.Harness, err)
	}
	if _, err := loaded.ResolveKey("unknown.redsock.ru"); err == nil {
		t.Error("expected error for unknown server")
	}
}
