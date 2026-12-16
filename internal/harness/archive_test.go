package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinkedInstallArchivesReplacedAndUnrelated(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".artel", "harness", "srv", "slim")

	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".agents/skills/artel-sync/scripts/artel_sync.py", "print('old')\n")
	write(".agents/skills/keep/SKILL.md", "# old keep\n")
	write(".agents/profiles/common/lessons.md", "# old lessons\n")
	write(".agents/profiles/common/keep.md", "# old profile\n")
	write(".agents/.machine-facts/99-local.md", "# local override\n")

	payload := map[string]string{
		".agents/skills/keep/SKILL.md":    "# new keep\n",
		".agents/profiles/common/keep.md": "# new profile\n",
	}
	zipFiles := map[string]string{
		"payload/.agents/skills/keep/SKILL.md":    payload[".agents/skills/keep/SKILL.md"],
		"payload/.agents/profiles/common/keep.md": payload[".agents/profiles/common/keep.md"],
		"manifest.json": manifestFor(t, payload, "0644"),
	}
	zipPath := buildZip(t, zipFiles)

	manifest, changes, fragments, err := Plan(zipPath, home)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	archive := PlanArchive(home, "slim", changes)
	if !archive.HasChanges() {
		t.Fatal("expected archive plan to have changes")
	}
	joined := strings.Join(archive.Unrelated, "\n")
	for _, want := range []string{".agents/skills/artel-sync/", ".agents/profiles/common/lessons.md"} {
		if !strings.Contains(joined, want) {
			t.Errorf("unrelated list missing %s:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "99-local.md") || strings.Contains(joined, "skills/keep/") {
		t.Errorf("managed/machine-local path wrongly marked unrelated:\n%s", joined)
	}

	archiveDir, err := ApplyWithOptions(home, changes, fragments, manifest.ReplaceHookCommands, &ApplyOptions{
		StateDir: stateDir,
		Link:     true,
		Archive:  archive,
	})
	if err != nil {
		t.Fatalf("ApplyWithOptions: %v", err)
	}
	if archiveDir == "" {
		t.Fatal("expected archive dir to be used")
	}

	for rel, want := range payload {
		dest := filepath.Join(home, filepath.FromSlash(rel))
		if !IsPayloadLink(dest, stateDir) {
			t.Errorf("%s is not a payload symlink", rel)
		}
		got, err := os.ReadFile(dest)
		if err != nil || string(got) != want {
			t.Errorf("read linked %s = %q, err %v", rel, got, err)
		}
	}
	for _, gone := range []string{".agents/skills/artel-sync", ".agents/profiles/common/lessons.md"} {
		if _, err := os.Lstat(filepath.Join(home, filepath.FromSlash(gone))); !os.IsNotExist(err) {
			t.Errorf("%s should have been moved out of home", gone)
		}
	}
	if got, err := os.ReadFile(filepath.Join(home, ".agents/.machine-facts/99-local.md")); err != nil || string(got) != "# local override\n" {
		t.Errorf("machine-local override changed: %q, err %v", got, err)
	}
	for rel, want := range map[string]string{
		".agents/skills/artel-sync/scripts/artel_sync.py": "print('old')\n",
		".agents/skills/keep/SKILL.md":                    "# old keep\n",
		".agents/profiles/common/lessons.md":              "# old lessons\n",
	} {
		arch, err := os.ReadFile(filepath.Join(archiveDir, filepath.FromSlash(rel)))
		if err != nil || string(arch) != want {
			t.Errorf("archive %s = %q, err %v", rel, arch, err)
		}
	}

	// A subsequent pull writes through the payload path without breaking the symlink.
	updated := []Change{{Target: ".agents/skills/keep/SKILL.md", Action: "replace", Content: []byte("# v2\n"), Mode: 0o644}}
	if _, err := ApplyWithOptions(home, updated, nil, nil, &ApplyOptions{StateDir: stateDir}); err != nil {
		t.Fatalf("pull-style update: %v", err)
	}
	if !IsPayloadLink(filepath.Join(home, ".agents/skills/keep/SKILL.md"), stateDir) {
		t.Error("pull-style update broke the symlink")
	}
	if got, _ := os.ReadFile(PayloadPath(stateDir, ".agents/skills/keep/SKILL.md")); string(got) != "# v2\n" {
		t.Errorf("payload after update = %q", got)
	}

	// Re-planning the original ZIP sees only the updated skill and no leftover unrelated files.
	_, changes2, _, err := Plan(zipPath, home)
	if err != nil {
		t.Fatalf("re-Plan over symlinks: %v", err)
	}
	if again := PlanArchive(home, "slim", changes2); len(again.Unrelated) != 0 {
		t.Errorf("second archive sweep found unexpected unrelated files: %v", again.Unrelated)
	}
}
