package cmds

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ruf-dev/artel/internal/harness"
	"github.com/ruf-dev/artel/internal/settings"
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

func TestSync_DiffAwareSkipsUnchangedVaultIO(t *testing.T) {
	t.Parallel()

	ruleBody := "# Rule\n"
	noteBody := "# Note\n"
	comp := harness.Composition{
		Version: 1,
		Blocks: []harness.Block{{
			Id:      "rule",
			Name:    "Rule",
			Sources: []string{".profiles/general/rule.md"},
		}},
		Profiles: []string{".profiles/head/note.md"},
	}
	agentsBody := harness.Materialize(comp, map[string]string{".profiles/general/rule.md": ruleBody})
	setupRaw, _ := json.Marshal(comp)

	contents := map[string][]byte{
		".harness/slim/setup":       setupRaw,
		".profiles/general/rule.md": []byte(ruleBody),
		".profiles/head/note.md":    []byte(noteBody),
		".agents/AGENTS.md":         []byte(agentsBody),
	}
	mtimes := map[string]int64{}
	for path := range contents {
		mtimes[path] = 100
	}
	var calls []string
	writes := map[string]int{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode rpc: %v", err)
		}
		if req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "test-session")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result":  map[string]any{"protocolVersion": mcpProtocolVersion},
			})
			return
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var text string
		switch req.Params.Name {
		case "list_files":
			calls = append(calls, "list_files")
			var entries []map[string]any
			for path, mtime := range mtimes {
				entries = append(entries, map[string]any{"path": path, "mtime": mtime})
			}
			raw, _ := json.Marshal(entries)
			text = string(raw)
		case "read_file":
			path := req.Params.Arguments["path"].(string)
			calls = append(calls, "read:"+path)
			text = string(contents[path])
		case "write_file":
			path := req.Params.Arguments["path"].(string)
			calls = append(calls, "write:"+path)
			writes[path]++
			contents[path] = []byte(req.Params.Arguments["content"].(string))
			mtimes[path]++
			text = "File written successfully"
		default:
			t.Errorf("unexpected tool %s", req.Params.Name)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"result":  map[string]any{"content": []map[string]any{{"type": "text", "text": text}}},
		})
	}))
	defer server.Close()

	srv := settings.Server{URL: server.URL, Token: "test"}
	home := t.TempDir()
	stateDir := harness.StateDir(home, srv.URL, "slim")

	for target, data := range map[string][]byte{
		".agents/AGENTS.md":                []byte(agentsBody),
		".agents/profiles/general/rule.md": []byte(ruleBody),
		".agents/profiles/head/note.md":    []byte(noteBody),
	} {
		full := filepath.Join(home, filepath.FromSlash(target))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := harness.SaveComposition(stateDir, setupRaw); err != nil {
		t.Fatal(err)
	}
	state := &harness.StateFile{
		SetupSHA256: harness.Sha256Hex(setupRaw),
		SetupMtime:  100,
		BlockMtimes: map[string]int64{".profiles/general/rule.md": 100},
		Files: map[string]harness.FileState{
			".agents/AGENTS.md": {
				Source: "composition", SHA256: harness.Sha256Hex([]byte(agentsBody)),
			},
			".agents/profiles/general/rule.md": {
				Source: ".profiles/general/rule.md", SHA256: harness.Sha256Hex([]byte(ruleBody)), VaultMtime: 100,
			},
			".agents/profiles/head/note.md": {
				Source: ".profiles/head/note.md", SHA256: harness.Sha256Hex([]byte(noteBody)), VaultMtime: 100,
			},
		},
	}
	if err := harness.SaveState(stateDir, state); err != nil {
		t.Fatal(err)
	}

	calls = nil
	if err := runPull(srv, home, stateDir, "slim", false, nil); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if len(calls) != 1 || calls[0] != "list_files" {
		t.Errorf("clean pull calls = %v, want [list_files]", calls)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents/backups")); !os.IsNotExist(err) {
		t.Errorf("clean pull created a backup directory: %v", err)
	}

	calls = nil
	if err := runPush(srv, home, stateDir, "slim", false, nil); err != nil {
		t.Fatalf("push: %v", err)
	}
	if len(calls) != 1 || calls[0] != "list_files" {
		t.Errorf("clean push calls = %v, want [list_files]", calls)
	}

	edited := []byte("# Note edited locally\n")
	if err := os.WriteFile(filepath.Join(home, ".agents/profiles/head/note.md"), edited, 0o644); err != nil {
		t.Fatal(err)
	}
	calls = nil
	if err := runPush(srv, home, stateDir, "slim", false, nil); err != nil {
		t.Fatalf("push edited: %v", err)
	}
	if len(calls) != 2 || calls[0] != "list_files" || calls[1] != "write:.profiles/head/note.md" {
		t.Errorf("edited push calls = %v, want [list_files write:.profiles/head/note.md]", calls)
	}
	if writes[".profiles/general/rule.md"] != 0 {
		t.Errorf("unchanged rule was rewritten %d times", writes[".profiles/general/rule.md"])
	}
}
