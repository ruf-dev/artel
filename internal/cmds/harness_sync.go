// Vault↔local sync for harness setups: pull, push, and three-way sync.
//
// State: ~/.artel/harness/<server>/<setup>/ holds setup.json (the fetched
// composition) and state.json (per-file sha256 of the last synced base).
// pull takes the vault side, push takes the local side; both refuse to
// clobber changes on the other side that were not seen at last sync unless
// --force is given. sync classifies every file and resolves with
// --take-local / --take-vault.
package cmds

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ruf-dev/artel/internal/harness"
	"github.com/ruf-dev/artel/internal/settings"
)

// harnessPull implements `artel harness pull [name] [--force]`.
func harnessPull(args []string) error {
	fs := flag.NewFlagSet("harness pull", flag.ContinueOnError)
	serverRef, force, err := syncFlags(fs)
	if err != nil {
		return err
	}
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}

	srv, home, stateDir, name, err := syncContext(*serverRef, positionals)
	if err != nil {
		return err
	}

	return runPull(srv, home, stateDir, name, *force, nil)
}

// harnessPush implements `artel harness push [name] [--force]`.
func harnessPush(args []string) error {
	fs := flag.NewFlagSet("harness push", flag.ContinueOnError)
	serverRef, force, err := syncFlags(fs)
	if err != nil {
		return err
	}
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}

	srv, home, stateDir, name, err := syncContext(*serverRef, positionals)
	if err != nil {
		return err
	}

	return runPush(srv, home, stateDir, name, *force, nil)
}

// harnessSync implements `artel harness sync [name] [--take-local|--take-vault]`.
func harnessSync(args []string) error {
	fs := flag.NewFlagSet("harness sync", flag.ContinueOnError)
	serverRef := serverRefFlag(fs)
	takeLocal := fs.Bool("take-local", false, "push local versions of non-clean files")
	takeVault := fs.Bool("take-vault", false, "pull vault versions of non-clean files")
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if *takeLocal && *takeVault {
		return errors.New("--take-local and --take-vault are mutually exclusive")
	}

	srv, home, stateDir, name, err := syncContext(*serverRef, positionals)
	if err != nil {
		return err
	}

	comp, err := harness.LoadComposition(stateDir)
	if err != nil {
		return fmt.Errorf("sync needs a previous pull or install (no cached setup.json): %w", err)
	}
	state, err := harness.LoadState(stateDir)
	if err != nil {
		return err
	}
	files, err := harness.SyncFiles(*comp)
	if err != nil {
		return err
	}

	vault := fetchVaultFiles(srv, files)
	local := readLocalFiles(home, files)
	setupRaw, setupErr := readVaultFile(srv, setupDocPath(name))

	statuses := classify(files, state, local, vault)
	setupStatus := "in-sync"
	if setupErr != nil {
		setupStatus = "unavailable: " + firstLine([]byte(setupErr.Error()))
	} else {
		setupHash := harness.Sha256Hex(setupRaw)
		localSetup, err := os.ReadFile(harness.SetupPath(stateDir))
		if err != nil {
			return fmt.Errorf("read cached setup.json: %w", err)
		}
		localHash := harness.Sha256Hex(localSetup)
		switch {
		case setupHash == localHash:
		case state.SetupSHA256 == "" || state.SetupSHA256 == setupHash:
			setupStatus = "vault-only-change"
		case state.SetupSHA256 == localHash:
			setupStatus = "local-only-change"
		default:
			setupStatus = "conflict"
		}
	}

	var takeLocalSet, takeVaultSet map[string]bool
	if *takeLocal || *takeVault {
		takeLocalSet = map[string]bool{}
		takeVaultSet = map[string]bool{}
		for _, s := range statuses {
			if s.Status == "in-sync" {
				continue
			}
			if *takeLocal && s.LocalExists {
				takeLocalSet[s.Target] = true
			} else if *takeVault && s.VaultExists {
				takeVaultSet[s.Target] = true
			}
		}
	}

	reportSync(name, statuses, setupStatus)

	if len(takeLocalSet) == 0 && len(takeVaultSet) == 0 {
		return nil
	}
	if err := runPush(srv, home, stateDir, name, true, takeLocalSet); err != nil {
		return err
	}
	return runPull(srv, home, stateDir, name, true, takeVaultSet)
}

// --- shared pieces ---

func syncFlags(fs *flag.FlagSet) (*string, *bool, error) {
	serverRef := serverRefFlag(fs)
	force := fs.Bool("force", false, "overwrite unseen changes on the other side (backs up first)")
	return serverRef, force, nil
}

func setupNameArg(positionals []string, fallback string) (string, error) {
	if len(positionals) == 1 {
		return normalizeSetupName(positionals[0]), nil
	}
	if len(positionals) == 0 {
		if fallback != "" {
			return normalizeSetupName(fallback), nil
		}
		return "", errors.New("no harness name given and none recorded for this server; run `artel harness install <name>` first")
	}
	return "", errors.New("usage: artel harness pull|push|sync [name]")
}

// normalizeSetupName maps user-facing names to the canonical state-dir name.
func normalizeSetupName(name string) string {
	if name == "" || name == "(default)" || name == "default" {
		return "default"
	}
	return name
}

func setupDocPath(name string) string {
	if name == "default" {
		return ".harness/setup"
	}
	return ".harness/" + name + "/setup"
}

func syncContext(serverRef string, positionals []string) (settings.Server, string, string, string, error) {
	s, err := settings.Load()
	if err != nil {
		return settings.Server{}, "", "", "", err
	}
	srv, err := s.Resolve(serverRef)
	if err != nil {
		return settings.Server{}, "", "", "", err
	}
	name, err := setupNameArg(positionals, srv.Harness)
	if err != nil {
		return settings.Server{}, "", "", "", err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return settings.Server{}, "", "", "", err
	}
	stateDir := harness.StateDir(home, srv.URL, name)
	return srv, home, stateDir, name, nil
}

// fetchComposition downloads and caches the setup document.
func fetchComposition(srv settings.Server, name, stateDir string) (*harness.Composition, []byte, error) {
	raw, err := readVaultFile(srv, setupDocPath(name))
	if err != nil {
		return nil, nil, fmt.Errorf("read setup document: %w", err)
	}
	var comp harness.Composition
	if err := json.Unmarshal(raw, &comp); err != nil {
		return nil, nil, fmt.Errorf("setup document is not valid JSON: %w", err)
	}
	if comp.Version < 1 {
		return nil, nil, errors.New("setup document has no version")
	}
	if err := harness.SaveComposition(stateDir, raw); err != nil {
		return nil, nil, err
	}
	return &comp, raw, nil
}

// runPull downloads vault content to local targets. only != nil restricts the
// sync to those targets (used by sync --take-vault).
func runPull(srv settings.Server, home, stateDir, name string, force bool, only map[string]bool) error {
	comp, _, err := fetchComposition(srv, name, stateDir)
	if err != nil {
		return err
	}
	state, err := harness.LoadState(stateDir)
	if err != nil {
		return err
	}
	files, err := harness.SyncFiles(*comp)
	if err != nil {
		return err
	}

	local := readLocalFiles(home, files)

	// Refuse to clobber local changes made since last sync.
	if !force {
		var blocked []string
		for _, f := range files {
			if only != nil && !only[f.Target] {
				continue
			}
			if f.Source == "composition" {
				continue
			}
			entry, known := state.Files[f.Target]
			localHash, exists := local[f.Target]
			if known && exists && localHash != entry.SHA256 {
				blocked = append(blocked, f.Target+" (local changes)")
			}
		}
		if len(blocked) > 0 {
			return refusal("local", blocked)
		}
	}

	// Block sources feed the regenerated agents file.
	sources := map[string]string{}
	for _, source := range harness.BlockSources(*comp) {
		data, err := readVaultFile(srv, source)
		if err != nil {
			return fmt.Errorf("read block source %s: %w", source, err)
		}
		sources[source] = string(data)
	}

	var changes []harness.Change
	newState := *state
	if newState.Files == nil {
		newState.Files = map[string]harness.FileState{}
	}
	for _, f := range files {
		if only != nil && !only[f.Target] {
			continue
		}
		var data []byte
		if f.Source == "composition" {
			data = []byte(harness.Materialize(*comp, sources))
		} else {
			content, err := readVaultFile(srv, f.Source)
			if err != nil {
				fmt.Printf("missing in vault, skipped: %s\n", f.Source)
				continue
			}
			data = content
		}
		action := "create"
		if _, ok := local[f.Target]; ok {
			action = "replace"
		}
		changes = append(changes, harness.Change{
			Target:  f.Target,
			Action:  action,
			Content: data,
			Mode:    fileMode(f.Target),
		})
		newState.Files[f.Target] = harness.FileState{
			Source: f.Source,
			SHA256: harness.Sha256Hex(data),
			Mode:   fmt.Sprintf("%04o", fileMode(f.Target)),
		}
	}

	setupRaw, err := readVaultFile(srv, setupDocPath(name))
	if err != nil {
		return err
	}
	newState.SetupSHA256 = harness.Sha256Hex(setupRaw)

	if len(changes) == 0 {
		fmt.Println("Already up to date.")
	} else {
		backup, err := harness.ApplyWithOptions(home, changes, nil, nil, &harness.ApplyOptions{StateDir: stateDir})
		if err != nil {
			return fmt.Errorf("pull failed: %w", err)
		}
		if backup != "" {
			fmt.Printf("Backups: %s\n", backup)
		}
	}

	if err := harness.SaveState(stateDir, &newState); err != nil {
		return err
	}
	fmt.Printf("State: %s\n", harness.StatePath(stateDir))
	return nil
}

// runPush uploads local targets to the vault. only != nil restricts the sync
// to those targets (used by sync --take-local). The generated agents file is
// never pushed — it is rebuilt from the composition server-side.
func runPush(srv settings.Server, home, stateDir, name string, force bool, only map[string]bool) error {
	comp, err := harness.LoadComposition(stateDir)
	if err != nil {
		return fmt.Errorf("push needs a previous pull or install (no cached setup.json): %w", err)
	}
	if comp.Version < 1 {
		return errors.New("cached setup.json is not a valid composition")
	}
	state, err := harness.LoadState(stateDir)
	if err != nil {
		return err
	}
	files, err := harness.SyncFiles(*comp)
	if err != nil {
		return err
	}
	if state.SetupSHA256 == "" && len(state.Files) == 0 {
		return errors.New("push needs a previous pull or install (empty state)")
	}

	vault := fetchVaultFiles(srv, files)
	local := readLocalFiles(home, files)

	if !force {
		var blocked []string
		for _, f := range files {
			if only != nil && !only[f.Target] {
				continue
			}
			if f.Source == "composition" {
				continue
			}
			entry, known := state.Files[f.Target]
			if !known {
				continue
			}
			if vaultHash, exists := vault[f.Target]; exists && vaultHash != entry.SHA256 {
				blocked = append(blocked, f.Target+" (vault changes)")
			}
		}
		if len(blocked) > 0 {
			return refusal("vault", blocked)
		}
	}

	newState := *state
	for _, f := range files {
		if only != nil && !only[f.Target] {
			continue
		}
		if f.Source == "composition" {
			continue
		}
		localHash, exists := local[f.Target]
		if !exists {
			fmt.Printf("missing locally, skipped: %s\n", f.Target)
			continue
		}
		data, _ := os.ReadFile(filepath.Join(home, filepath.FromSlash(f.Target)))
		if err := writeVaultFile(srv, f.Source, data); err != nil {
			return fmt.Errorf("push %s: %w", f.Source, err)
		}
		fmt.Printf("pushed: %s -> %s\n", f.Target, f.Source)
		newState.Files[f.Target] = harness.FileState{
			Source: f.Source,
			SHA256: localHash,
			Mode:   fmt.Sprintf("%04o", fileMode(f.Target)),
		}
	}

	// Push the setup document if the cached copy diverged from the vault.
	setupRaw, err := readVaultFile(srv, setupDocPath(name))
	if err != nil {
		return fmt.Errorf("read setup document: %w", err)
	}
	localSetup, err := os.ReadFile(harness.SetupPath(stateDir))
	if err != nil {
		return fmt.Errorf("read cached setup.json: %w", err)
	}
	if harness.Sha256Hex(localSetup) != harness.Sha256Hex(setupRaw) {
		if state.SetupSHA256 != "" && harness.Sha256Hex(setupRaw) != state.SetupSHA256 && !force {
			return refusal("vault", []string{setupDocPath(name) + " (vault changes)"})
		}
		if err := writeVaultFile(srv, setupDocPath(name), localSetup); err != nil {
			return fmt.Errorf("push setup document: %w", err)
		}
		fmt.Printf("pushed: setup.json -> %s\n", setupDocPath(name))
	}
	newState.SetupSHA256 = harness.Sha256Hex(localSetup)

	return harness.SaveState(stateDir, &newState)
}

// --- classification ---

type fileStatus struct {
	Target      string
	Source      string
	Status      string // in-sync | local-only-change | vault-only-change | conflict | missing-local | missing-vault | removed-from-setup
	LocalExists bool
	VaultExists bool
}

func classify(
	files []harness.SyncFile, state *harness.StateFile,
	local, vault map[string]string,
) []fileStatus {
	inSetup := map[string]bool{}
	out := make([]fileStatus, 0, len(files))
	for _, f := range files {
		inSetup[f.Target] = true
		localHash, localOK := local[f.Target]
		vaultHash, vaultOK := vault[f.Target]
		if f.Source == "composition" {
			// The agents file is generated locally; there is no vault original.
			vaultHash, vaultOK = localHash, true
		}
		entry, known := state.Files[f.Target]

		status := "in-sync"
		switch {
		case !vaultOK && f.Source != "composition":
			status = "missing-vault"
		case !localOK:
			status = "missing-local"
		case !known:
			if localHash != vaultHash {
				status = "conflict"
			}
		case localHash != entry.SHA256 && vaultHash == entry.SHA256:
			status = "local-only-change"
		case vaultHash != entry.SHA256 && localHash == entry.SHA256:
			status = "vault-only-change"
		case localHash != entry.SHA256 && vaultHash != entry.SHA256 && localHash != vaultHash:
			status = "conflict"
		}

		out = append(out, fileStatus{
			Target:      f.Target,
			Source:      f.Source,
			Status:      status,
			LocalExists: localOK,
			VaultExists: vaultOK,
		})
	}

	// State entries no longer present in the composition.
	var removed []string
	for target := range state.Files {
		if !inSetup[target] {
			removed = append(removed, target)
		}
	}
	sort.Strings(removed)
	for _, target := range removed {
		out = append(out, fileStatus{Target: target, Status: "removed-from-setup", LocalExists: true})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Target < out[j].Target })
	return out
}

func reportSync(name string, statuses []fileStatus, setupStatus string) {
	fmt.Printf("%-44s %s\n", setupDocPath(name), setupStatus)
	counts := map[string]int{}
	for _, s := range statuses {
		counts[s.Status]++
		fmt.Printf("%-44s %s\n", s.Target, s.Status)
	}
	fmt.Println("---")
	fmt.Printf("in-sync: %d, local-only: %d, vault-only: %d, conflict: %d, missing: %d\n",
		counts["in-sync"], counts["local-only-change"], counts["vault-only-change"],
		counts["conflict"], counts["missing-local"]+counts["missing-vault"])
	fmt.Println("resolve with: artel harness sync [name] --take-local | --take-vault")
}

// --- vault IO ---

// readVaultFile reads a vault path as raw bytes. Markdown notes and harness
// setup documents come back as text; other files come back base64-encoded in
// a resource blob — both shapes are handled.
func readVaultFile(srv settings.Server, path string) ([]byte, error) {
	raw, err := mcpCallRaw(srv, "read_file", map[string]any{"path": path})
	if err != nil {
		return nil, err
	}
	var content []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Resource *struct {
			Blob string `json:"blob"`
		} `json:"resource"`
	}
	if err := json.Unmarshal([]byte(raw), &content); err == nil && len(content) > 0 {
		if content[0].Resource != nil && content[0].Resource.Blob != "" {
			return base64.StdEncoding.DecodeString(content[0].Resource.Blob)
		}
		if content[0].Text != "" {
			return []byte(content[0].Text), nil
		}
	}
	// Plain text result (mcpCall already unwrapped a single text item).
	if len(strings.TrimSpace(raw)) > 0 && !strings.HasPrefix(strings.TrimSpace(raw), "[") {
		return []byte(raw), nil
	}
	return nil, fmt.Errorf("read_file %s: unrecognized result shape: %s", path, firstLine([]byte(raw)))
}

// writeVaultFile writes bytes to a vault path. Markdown notes and harness
// setup documents take raw text; other files must be base64.
func writeVaultFile(srv settings.Server, path string, data []byte) error {
	content := string(data)
	if !strings.HasSuffix(path, ".md") && !isSetupDocPath(path) {
		content = base64.StdEncoding.EncodeToString(data)
	}
	_, err := mcpCall(srv, "write_file", map[string]any{"path": path, "content": content})
	return err
}

func isSetupDocPath(path string) bool {
	return path == ".harness/setup" ||
		(strings.HasPrefix(path, ".harness/") && strings.HasSuffix(path, "/setup") &&
			!strings.Contains(strings.TrimSuffix(strings.TrimPrefix(path, ".harness/"), "/setup"), "/"))
}

// fetchVaultFiles downloads every sync file's vault content keyed by target.
// Missing vault files are omitted from the map.
func fetchVaultFiles(srv settings.Server, files []harness.SyncFile) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		if f.Source == "composition" {
			continue
		}
		data, err := readVaultFile(srv, f.Source)
		if err != nil {
			continue
		}
		out[f.Target] = harness.Sha256Hex(data)
	}
	return out
}

func readLocalFiles(home string, files []harness.SyncFile) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(f.Target)))
		if err != nil {
			continue
		}
		out[f.Target] = harness.Sha256Hex(data)
	}
	return out
}

func fileMode(target string) os.FileMode {
	if strings.HasSuffix(target, ".py") || strings.HasSuffix(target, ".sh") {
		return 0o755
	}
	return 0o644
}

func refusal(side string, blocked []string) error {
	sort.Strings(blocked)
	var b strings.Builder
	fmt.Fprintf(&b, "refusing to overwrite unseen %s changes:\n", side)
	for _, item := range blocked {
		fmt.Fprintf(&b, "  %s\n", item)
	}
	if side == "vault" {
		b.WriteString("run `artel harness pull` first, or re-run with --force to overwrite (a backup is made first)")
	} else {
		b.WriteString("re-run with --force to overwrite (a backup is made first)")
	}
	return errors.New(b.String())
}
