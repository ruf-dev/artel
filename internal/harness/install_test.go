package harness

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func buildZip(t *testing.T, files map[string]string) string {
	t.Helper()
	f, err := os.CreateTemp("", "test-harness-*.zip")
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return f.Name()
}

func manifestFor(t *testing.T, files map[string]string, mode string) string {
	t.Helper()
	var m Manifest
	m.Version = 1
	m.Name = "test"
	for target, content := range files {
		digest := sha256.Sum256([]byte(content))
		m.Files = append(m.Files, ManifestFile{
			Source: "payload/" + target, Target: target,
			Sha256: hex.EncodeToString(digest[:]), Mode: mode,
		})
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPlanApplyInstallsFilesAndMergesHooks(t *testing.T) {
	home := t.TempDir()

	skill := "# test skill\n"
	hookScript := "#!/bin/sh\necho hi\n"
	hookFragment := "[[hooks]]\nevent = \"Stop\"\ncommand = \"python3 ~/.kimi-code/hooks/test-hook.py\"\n"

	payload := map[string]string{
		".agents/skills/test/SKILL.md":     skill,
		".kimi-code/hooks/test-hook.py":    hookScript,
		".kimi-code/hooks/kimi-hooks.toml": hookFragment,
	}
	zipFiles := map[string]string{}
	for name, content := range payload {
		zipFiles["payload/"+name] = content
	}
	zipFiles["manifest.json"] = manifestFor(t, payload, "0755")
	zipFiles["install.py"] = "# unused by artel-bin\n"
	zipFiles["README.md"] = "test\n"

	zipPath := buildZip(t, zipFiles)

	manifest, changes, fragments, err := Plan(zipPath, home)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(fragments) != 1 {
		t.Fatalf("expected 1 hook fragment, got %d", len(fragments))
	}

	backup, err := Apply(home, changes, fragments, manifest.ReplaceHookCommands)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if backup != "" {
		t.Fatalf("expected no backup on fresh install, got %s", backup)
	}

	for target, want := range payload {
		got, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(target)))
		if err != nil {
			t.Fatalf("read %s: %v", target, err)
		}
		if string(got) != want {
			t.Errorf("%s content mismatch", target)
		}
	}
	info, err := os.Stat(filepath.Join(home, ".kimi-code/hooks/test-hook.py"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("hook mode = %v, want 0755", info.Mode().Perm())
	}

	config, err := os.ReadFile(filepath.Join(home, ".kimi-code/config.toml"))
	if err != nil {
		t.Fatalf("config not merged: %v", err)
	}
	want := "[[hooks]]\nevent = \"Stop\"\ncommand = \"python3 ~/.kimi-code/hooks/test-hook.py\"\n"
	if string(config) != want {
		t.Errorf("config.toml = %q, want %q", string(config), want)
	}
}

func TestPlanRejectsTamperedPayload(t *testing.T) {
	home := t.TempDir()
	payload := map[string]string{".agents/skills/test/SKILL.md": "original\n"}
	zipFiles := map[string]string{
		"payload/.agents/skills/test/SKILL.md": "tampered\n",
		"manifest.json":                        manifestFor(t, payload, "0644"),
	}
	zipPath := buildZip(t, zipFiles)

	if _, _, _, err := Plan(zipPath, home); err == nil {
		t.Fatal("expected digest mismatch error")
	}
}

func TestPlanRejectsSensitiveTarget(t *testing.T) {
	home := t.TempDir()
	payload := map[string]string{"credentials/token.txt": "x\n"}
	zipFiles := map[string]string{
		"payload/credentials/token.txt": "x\n",
		"manifest.json":                 manifestFor(t, payload, "0644"),
	}
	zipPath := buildZip(t, zipFiles)

	if _, _, _, err := Plan(zipPath, home); err == nil {
		t.Fatal("expected sensitive-path rejection")
	}
}

func TestSecondApplyIsNoOp(t *testing.T) {
	home := t.TempDir()
	payload := map[string]string{".agents/skills/test/SKILL.md": "# test\n"}
	zipFiles := map[string]string{
		"payload/.agents/skills/test/SKILL.md": "# test\n",
		"manifest.json":                        manifestFor(t, payload, "0644"),
	}
	zipPath := buildZip(t, zipFiles)

	_, changes, fragments, err := Plan(zipPath, home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(home, changes, fragments, nil); err != nil {
		t.Fatal(err)
	}

	_, changes, _, err = Plan(zipPath, home)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Action != "unchanged" {
			t.Errorf("second plan action = %s, want unchanged", c.Action)
		}
	}
}
