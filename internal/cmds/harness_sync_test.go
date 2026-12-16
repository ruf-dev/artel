package cmds

import (
	"testing"

	"github.com/ruf-dev/artel/internal/harness"
)

func TestClassify_ThreeWay(t *testing.T) {
	t.Parallel()

	files := []harness.SyncFile{
		{Source: ".profiles/a.md", Target: ".agents/profiles/a.md"},
		{Source: ".profiles/b.md", Target: ".agents/profiles/b.md"},
		{Source: ".profiles/c.md", Target: ".agents/profiles/c.md"},
		{Source: ".profiles/d.md", Target: ".agents/profiles/d.md"},
		{Source: ".profiles/new.md", Target: ".agents/profiles/new.md"},
	}
	state := &harness.StateFile{
		Files: map[string]harness.FileState{
			".agents/profiles/a.md":    {Source: ".profiles/a.md", SHA256: "base-a"},
			".agents/profiles/b.md":    {Source: ".profiles/b.md", SHA256: "base-b"},
			".agents/profiles/c.md":    {Source: ".profiles/c.md", SHA256: "base-c"},
			".agents/profiles/d.md":    {Source: ".profiles/d.md", SHA256: "base-d"},
			".agents/profiles/gone.md": {Source: ".profiles/gone.md", SHA256: "base-g"},
		},
	}
	local := map[string]string{
		".agents/profiles/a.md": "local-a", // changed locally
		".agents/profiles/b.md": "base-b",
		".agents/profiles/c.md": "local-c", // conflict
		".agents/profiles/d.md": "base-d",
		// new.md missing locally
	}
	vault := map[string]string{
		".agents/profiles/a.md":   "base-a",
		".agents/profiles/b.md":   "vault-b", // changed in vault
		".agents/profiles/c.md":   "vault-c",
		".agents/profiles/d.md":   "base-d",
		".agents/profiles/new.md": "vault-new",
	}

	got := map[string]string{}
	for _, s := range classify(files, state, local, vault) {
		got[s.Target] = s.Status
	}

	want := map[string]string{
		".agents/profiles/a.md":    "local-only-change",
		".agents/profiles/b.md":    "vault-only-change",
		".agents/profiles/c.md":    "conflict",
		".agents/profiles/d.md":    "in-sync",
		".agents/profiles/new.md":  "missing-local",
		".agents/profiles/gone.md": "removed-from-setup",
	}
	for target, status := range want {
		if got[target] != status {
			t.Errorf("%s: got %q, want %q", target, got[target], status)
		}
	}
}

func TestSetupNameArg_FallsBackToInstalledHarness(t *testing.T) {
	t.Parallel()

	if got, err := setupNameArg(nil, "slim"); err != nil || got != "slim" {
		t.Errorf("fallback: got %q, err %v", got, err)
	}
	if got, err := setupNameArg([]string{"home"}, "slim"); err != nil || got != "home" {
		t.Errorf("explicit override: got %q, err %v", got, err)
	}
	if _, err := setupNameArg(nil, ""); err == nil {
		t.Error("expected error when neither arg nor installed harness is set")
	}
	if _, err := setupNameArg([]string{"a", "b"}, "slim"); err == nil {
		t.Error("expected usage error for two positional names")
	}
}

func TestClassify_NewFileIdenticalBothSides(t *testing.T) {
	t.Parallel()

	files := []harness.SyncFile{{Source: ".profiles/n.md", Target: ".agents/profiles/n.md"}}
	state := &harness.StateFile{Files: map[string]harness.FileState{}}
	local := map[string]string{".agents/profiles/n.md": "same"}
	vault := map[string]string{".agents/profiles/n.md": "same"}

	statuses := classify(files, state, local, vault)
	if statuses[0].Status != "in-sync" {
		t.Errorf("got %q, want in-sync", statuses[0].Status)
	}
}
