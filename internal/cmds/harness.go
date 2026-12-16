package cmds

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/ruf-dev/artel/internal/harness"
	"github.com/ruf-dev/artel/internal/settings"
)

// Harness implements `artel harness install <name>`: asks the server for a
// one-time download link via the MCP tool get_harness_download_link, fetches
// the setup ZIP, and installs it natively (no install.py).
func Harness(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: artel harness install <name> [--server <url>] [--yes]")
	}
	switch args[0] {
	case "install":
		return harnessInstall(args[1:])
	case "list":
		return HarnessList(args[1:])
	case "pull":
		return harnessPull(args[1:])
	case "push":
		return harnessPush(args[1:])
	case "sync":
		return harnessSync(args[1:])
	default:
		return fmt.Errorf("unknown harness command %q: use install, list, pull, push, or sync", args[0])
	}
}

func harnessInstall(args []string) error {
	fs := flag.NewFlagSet("harness install", flag.ContinueOnError)
	serverRef := serverRefFlag(fs)
	yes := fs.Bool("yes", false, "apply without prompting")
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(positionals) != 1 {
		return errors.New("usage: artel harness install <name> [--server <url>] [--yes]")
	}
	name := positionals[0]

	s, err := settings.Load()
	if err != nil {
		return err
	}
	serverKey, err := s.ResolveKey(*serverRef)
	if err != nil {
		return err
	}
	srv := s.Servers[serverKey]

	downloadURL, err := harnessDownloadLink(srv, name)
	if err != nil {
		return err
	}

	zipPath, err := downloadToTemp(downloadURL, name)
	if err != nil {
		return err
	}
	defer os.Remove(zipPath)

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	canonical := normalizeSetupName(name)
	stateDir := harness.StateDir(home, srv.URL, canonical)

	manifest, changes, hookFragments, err := harness.Plan(zipPath, home)
	if err != nil {
		return err
	}
	archivePlan := harness.PlanArchive(home, canonical, changes)

	harness.SortTargets(changes)
	harness.Report(changes, home, hookFragments, manifest.ReplaceHookCommands)
	harness.ReportArchive(archivePlan)

	pending := 0
	unlinked := 0
	for _, c := range changes {
		if c.Action != "unchanged" {
			pending++
		}
		if !harness.IsPayloadLink(filepath.Join(home, filepath.FromSlash(c.Target)), stateDir) {
			unlinked++
		}
	}
	if pending == 0 && unlinked == 0 && len(hookFragments) == 0 && len(manifest.ReplaceHookCommands) == 0 {
		fmt.Println("Already installed; no changes.")
		return recordDefaultHarness(s, serverKey, canonical)
	}

	if !*yes {
		fmt.Print("Apply these changes? [y/N] ")
		var answer string
		fmt.Scanln(&answer)
		if !isYes(answer) {
			fmt.Println("Cancelled.")
			return nil
		}
	}

	backup, err := harness.ApplyWithOptions(home, changes, hookFragments, manifest.ReplaceHookCommands, &harness.ApplyOptions{
		StateDir: stateDir,
		Link:     true,
		Archive:  archivePlan,
	})
	if err != nil {
		return fmt.Errorf("install failed: %w", err)
	}
	if backup != "" && !archivePlan.HasChanges() {
		fmt.Printf("Backups: %s\n", backup)
	}
	if archivePlan.HasChanges() {
		fmt.Printf("Archived replaced/unrelated files to %s\n", backup)
	}
	if err := saveInstallState(srv, canonical, home); err != nil {
		fmt.Fprintf(os.Stderr, "warning: sync state not saved (pull/push unavailable until a pull): %v\n", err)
	}
	return recordDefaultHarness(s, serverKey, canonical)
}

func recordDefaultHarness(s *settings.Settings, serverKey, name string) error {
	srv := s.Servers[serverKey]
	srv.Harness = name
	s.Servers[serverKey] = srv
	if err := s.Save(); err != nil {
		return err
	}
	fmt.Printf("Default harness for %s: %s (pull/push/sync can omit the name)\n", serverKey, name)
	return nil
}

// saveInstallState records the setup composition and per-file hashes after an
// install, so a later `harness push`/`sync` has a sync base.
func saveInstallState(srv settings.Server, name, home string) error {
	canonical := normalizeSetupName(name)
	stateDir := harness.StateDir(home, srv.URL, canonical)
	comp, _, err := fetchComposition(srv, canonical, stateDir)
	if err != nil {
		return err
	}
	files, err := harness.SyncFiles(*comp)
	if err != nil {
		return err
	}
	state := &harness.StateFile{Files: map[string]harness.FileState{}}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(f.Target)))
		if err != nil {
			continue
		}
		state.Files[f.Target] = harness.FileState{
			Source: f.Source,
			SHA256: harness.Sha256Hex(data),
			Mode:   fmt.Sprintf("%04o", fileMode(f.Target)),
		}
	}
	raw, err := readVaultFile(srv, setupDocPath(canonical))
	if err != nil {
		return err
	}
	state.SetupSHA256 = harness.Sha256Hex(raw)
	return harness.SaveState(stateDir, state)
}

// harnessDownloadLink calls the MCP tools/call endpoint for
// get_harness_download_link and returns the one-time URL from its JSON result.
func harnessDownloadLink(srv settings.Server, name string) (string, error) {
	text, err := mcpCall(srv, "get_harness_download_link", map[string]any{"name": name})
	if err != nil {
		return "", err
	}
	var payload struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil || payload.URL == "" {
		return "", fmt.Errorf("get_harness_download_link: malformed tool result: %s", firstLine([]byte(text)))
	}
	return payload.URL, nil
}

func downloadToTemp(rawURL, name string) (string, error) {
	resp, err := http.Get(rawURL) //nolint:gosec // URL comes from our own server
	if err != nil {
		return "", fmt.Errorf("download setup: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return "", fmt.Errorf("download setup: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}

	tmp, err := os.CreateTemp("", "artel-harness-"+sanitize(name)+"-*.zip")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(tmp, io.LimitReader(resp.Body, 1<<30))
	closeErr := tmp.Close()
	if err != nil {
		os.Remove(tmp.Name())
		return "", fmt.Errorf("download setup: %w", err)
	}
	if closeErr != nil {
		os.Remove(tmp.Name())
		return "", closeErr
	}
	return tmp.Name(), nil
}

// parseInterspersed extracts known flag values and positional arguments,
// allowing flags to appear after positional arguments. Supports
// -flag value, --flag value, -flag=value, --flag=value.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positionals []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if len(arg) < 2 || arg[0] != '-' {
			positionals = append(positionals, arg)
			continue
		}
		name := strings.TrimLeft(arg, "-")
		value := ""
		hasValue := false
		if eq := strings.Index(name, "="); eq >= 0 {
			value, name, hasValue = name[eq+1:], name[:eq], true
		}
		f := fs.Lookup(name)
		if f == nil {
			return nil, fmt.Errorf("unknown flag -%s", name)
		}
		if !hasValue {
			if isBoolFlag(f) {
				value = "true"
			} else {
				if i+1 >= len(args) {
					return nil, fmt.Errorf("flag needs an argument: -%s", name)
				}
				i++
				value = args[i]
			}
		}
		if err := fs.Set(name, value); err != nil {
			return nil, err
		}
	}
	return positionals, nil
}

func isBoolFlag(f *flag.Flag) bool {
	_, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok
}

func sanitize(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}
