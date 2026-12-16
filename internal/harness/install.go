// Package harness installs an artel Harness setup ZIP natively —
// a Go port of the server-shipped installer/install.py: manifest validation,
// digest checks, backups, atomic writes, and kimi-hooks.toml merging into
// ~/.kimi-code/config.toml.
package harness

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Manifest struct {
	Version             int            `json:"version"`
	Name                string         `json:"name"`
	Files               []ManifestFile `json:"files"`
	ReplaceHookCommands []string       `json:"replaceHookCommands,omitempty"`
}

type ManifestFile struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Sha256 string `json:"sha256"`
	Mode   string `json:"mode"`
}

type Change struct {
	Target  string
	Action  string // create, replace, unchanged
	Content []byte
	Mode    os.FileMode
}

var errInvalid = errors.New("invalid, sensitive, or duplicate installation path")

// Plan reads a setup ZIP, validates its manifest and digests, and computes
// the change list against home. It returns the payload entries for applying.
func Plan(zipPath, home string) (*Manifest, []Change, []string, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open setup archive: %w", err)
	}
	defer r.Close()

	entries := map[string][]byte{}
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, nil, nil, fmt.Errorf("read %s: %w", f.Name, err)
		}
		data, err := io.ReadAll(io.LimitReader(rc, 1<<30))
		rc.Close()
		if err != nil {
			return nil, nil, nil, fmt.Errorf("read %s: %w", f.Name, err)
		}
		entries[f.Name] = data
	}

	rawManifest, ok := entries["manifest.json"]
	if !ok {
		return nil, nil, nil, errors.New("archive has no manifest.json")
	}
	var manifest Manifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		return nil, nil, nil, fmt.Errorf("parse manifest.json: %w", err)
	}
	if manifest.Version != 1 || manifest.Files == nil {
		return nil, nil, nil, errors.New("unsupported manifest version")
	}
	for _, cmd := range manifest.ReplaceHookCommands {
		if cmd == "" || strings.ContainsAny(cmd, "\r\n") {
			return nil, nil, nil, fmt.Errorf("invalid replaceHookCommands entry: %q", cmd)
		}
	}

	var changes []Change
	var hookFragments []string
	seen := map[string]bool{}

	for _, item := range manifest.Files {
		if !validTarget(item.Target) || seen[strings.ToLower(item.Target)] || item.Source != "payload/"+item.Target {
			return nil, nil, nil, fmt.Errorf("%w: %s", errInvalid, item.Target)
		}
		if item.Mode != "0644" && item.Mode != "0755" {
			return nil, nil, nil, fmt.Errorf("invalid mode for %s: %s", item.Target, item.Mode)
		}
		seen[strings.ToLower(item.Target)] = true

		if err := checkParents(home, item.Target); err != nil {
			return nil, nil, nil, err
		}
		content, ok := entries[item.Source]
		if !ok {
			return nil, nil, nil, fmt.Errorf("archive missing %s", item.Source)
		}
		digest := sha256.Sum256(content)
		if hex.EncodeToString(digest[:]) != item.Sha256 {
			return nil, nil, nil, fmt.Errorf("digest mismatch: %s", item.Target)
		}

		mode, _ := strconv.ParseUint(item.Mode, 8, 32)
		dest := filepath.Join(home, filepath.FromSlash(item.Target))
		action := "create"
		if _, err := os.Lstat(dest); err == nil {
			action = "replace"
		}
		if info, err := os.Stat(dest); err == nil {
			if info.IsDir() {
				return nil, nil, nil, fmt.Errorf("destination is not a file: %s", dest)
			}
			if existing, err := os.ReadFile(dest); err == nil &&
				string(existing) == string(content) && info.Mode().Perm() == os.FileMode(mode) {
				action = "unchanged"
			}
		}
		changes = append(changes, Change{Target: item.Target, Action: action, Content: content, Mode: os.FileMode(mode)})

		if path.Base(item.Target) == "kimi-hooks.toml" {
			hookFragments = append(hookFragments, string(content))
		}
	}

	for target := range seen {
		if target == "." {
			continue
		}
		parts := strings.Split(target, "/")
		for i := 1; i < len(parts); i++ {
			if seen[strings.ToLower(strings.Join(parts[:i], "/"))] {
				return nil, nil, nil, fmt.Errorf("file and directory collision: %s", target)
			}
		}
	}

	return &manifest, changes, hookFragments, nil
}

func validTarget(target string) bool {
	if target == "" || target == "." || strings.ContainsAny(target, "\\\r\n") {
		return false
	}
	if strings.HasPrefix(target, "/") || path.Clean(target) != target {
		return false
	}
	for _, part := range strings.Split(target, "/") {
		lower := strings.ToLower(part)
		if part == ".." {
			return false
		}
		if lower == "credentials" || lower == "credential" || lower == "sessions" || lower == "session" ||
			lower == "oauth" || lower == "secrets" || lower == "secret" || lower == ".env" ||
			strings.Contains(lower, "token") || strings.HasSuffix(lower, ".key") {
			return false
		}
	}
	return true
}

func checkParents(home, relative string) error {
	current := home
	parts := strings.Split(relative, "/")
	for i, part := range parts {
		current = filepath.Join(current, part)
		if info, err := os.Lstat(current); err == nil && info.Mode()&os.ModeSymlink != 0 {
			if i == len(parts)-1 {
				break
			}
			return fmt.Errorf("symlink in path: %s", current)
		}
		if i < len(parts)-1 {
			if info, err := os.Stat(current); err == nil && !info.IsDir() {
				return fmt.Errorf("parent is not a directory: %s", current)
			}
		}
	}
	return nil
}

// Report prints the preview of planned changes.
func Report(changes []Change, home string, hookFragments []string, replace []string) {
	for _, c := range changes {
		fmt.Printf("%s: %s\n", c.Action, filepath.Join(home, filepath.FromSlash(c.Target)))
	}
	if len(hookFragments) > 0 || (len(replace) > 0 && fileExists(filepath.Join(home, ".kimi-code", "config.toml"))) {
		fmt.Printf("merge hooks: %s\n", filepath.Join(home, ".kimi-code", "config.toml"))
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ApplyOptions controls linked installs: payload files are stored under
// StateDir/payload and home targets become symlinks to them. Replaced files,
// converted plain files, and config backups move into Archive when provided.
type ApplyOptions struct {
	StateDir string
	Link     bool
	Archive  *ArchivePlan
}

// Apply writes changed files (backing up replaced ones under
// ~/.agents/backups) and merges kimi hook fragments into the Kimi config.
func Apply(home string, changes []Change, hookFragments []string, replaceCommands []string) (string, error) {
	return ApplyWithOptions(home, changes, hookFragments, replaceCommands, nil)
}

// ApplyWithOptions applies changes either as plain files or as symlinks into
// StateDir/payload, then merges kimi hook fragments into ~/.kimi-code/config.toml.
func ApplyWithOptions(home string, changes []Change, hookFragments []string, replaceCommands []string, opts *ApplyOptions) (string, error) {
	backup := ""
	linked := opts != nil && opts.Link && opts.StateDir != ""
	archiveDir := ""
	if opts != nil && opts.Archive.HasChanges() {
		var err error
		archiveDir, err = reserveArchiveDir(opts.Archive.Dir)
		if err != nil {
			return "", err
		}
		for _, rel := range opts.Archive.Unrelated {
			cleanRel := strings.TrimSuffix(rel, "/")
			src := filepath.Join(home, filepath.FromSlash(cleanRel))
			if err := moveIntoArchive(archiveDir, src, cleanRel); err != nil {
				return "", fmt.Errorf("archive unrelated %s: %w", rel, err)
			}
		}
	}

	for _, c := range changes {
		dest := filepath.Join(home, filepath.FromSlash(c.Target))
		if err := checkParents(home, c.Target); err != nil {
			return backup, err
		}
		if linked {
			payload := PayloadPath(opts.StateDir, c.Target)
			alreadyLinked := IsPayloadLink(dest, opts.StateDir)
			if c.Action == "unchanged" && alreadyLinked {
				continue
			}
			if archiveDir != "" {
				if _, err := os.Lstat(dest); err == nil {
					if err := archiveExisting(archiveDir, dest, c.Target, opts.StateDir); err != nil {
						return backup, err
					}
				}
			} else if c.Action == "replace" {
				var err error
				backup, err = backupFile(home, backup, c.Target)
				if err != nil {
					return backup, err
				}
			}
			if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
				return backup, err
			}
			if err := writeAtomic(payload, c.Content, c.Mode); err != nil {
				return backup, err
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return backup, err
			}
			if err := os.Symlink(payload, dest); err != nil {
				if err := writeAtomic(dest, c.Content, c.Mode); err != nil {
					return backup, err
				}
			}
			fmt.Printf("%s (linked): %s\n", c.Action, dest)
			continue
		}

		if c.Action == "unchanged" {
			continue
		}
		if c.Action == "replace" {
			if archiveDir != "" {
				if err := archiveExisting(archiveDir, dest, c.Target, ""); err != nil {
					return backup, err
				}
			} else {
				var err error
				backup, err = backupFile(home, backup, c.Target)
				if err != nil {
					return backup, err
				}
			}
		}
		writeDest := dest
		if opts != nil && opts.StateDir != "" && IsPayloadLink(dest, opts.StateDir) {
			writeDest = PayloadPath(opts.StateDir, c.Target)
		}
		if err := writeAtomic(writeDest, c.Content, c.Mode); err != nil {
			return backup, err
		}
		fmt.Printf("%s: %s\n", c.Action, dest)
	}

	archiveDirOut := archiveDir
	if archiveDirOut == "" {
		archiveDirOut = backup
	}
	var err error
	archiveDirOut, err = mergeKimiHooks(home, hookFragments, replaceCommands, archiveDirOut)
	if archiveDir != "" && archiveDirOut != archiveDir {
		return archiveDir, err
	}
	return archiveDirOut, err
}

func reserveArchiveDir(dir string) (string, error) {
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return dir, nil
	}
	for i := 1; ; i++ {
		candidate := fmt.Sprintf("%s-%d", dir, i)
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate, nil
		}
	}
}

func writeAtomic(dest string, content []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".harness-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	return os.Rename(tmpName, dest)
}

func newBackupDir(home string) (string, error) {
	root := filepath.Join(home, ".agents", "backups")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(root, time.Now().Format("20060102-150405-"))
	if err != nil {
		return "", err
	}
	return dir, nil
}

func backupFile(home, backup, relative string) (string, error) {
	if backup == "" {
		var err error
		backup, err = newBackupDir(home)
		if err != nil {
			return "", err
		}
	}
	dest := filepath.Join(backup, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return backup, err
	}
	src := filepath.Join(home, filepath.FromSlash(relative))
	data, err := os.ReadFile(src)
	if err != nil {
		return backup, err
	}
	info, _ := os.Stat(src)
	mode := os.FileMode(0o644)
	if info != nil {
		mode = info.Mode().Perm()
	}
	return backup, writeAtomic(dest, data, mode)
}

// --- kimi-hooks.toml merging (port of install.py) ---

type hookBlock struct {
	lines   []string
	event   string
	command string
}

func parseTOMLString(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if len(value) < 2 || (value[0] != '"' && value[0] != '\'') {
		return "", fmt.Errorf("expected TOML string: %s", raw)
	}
	quote := value[0]
	var out strings.Builder
	i := 1
	for i < len(value) {
		ch := value[i]
		if quote == '"' && ch == '\\' {
			i++
			if i >= len(value) {
				return "", fmt.Errorf("unterminated escape in TOML string: %s", raw)
			}
			out.WriteByte(value[i])
			i++
			continue
		}
		if ch == quote {
			rest := strings.TrimSpace(value[i+1:])
			if rest != "" && !strings.HasPrefix(rest, "#") {
				return "", fmt.Errorf("unexpected trailing content in TOML string: %s", raw)
			}
			return out.String(), nil
		}
		out.WriteByte(ch)
		i++
	}
	return "", fmt.Errorf("unterminated TOML string: %s", raw)
}

func parseHookKV(line string) (string, string, bool, error) {
	stripped := strings.TrimSpace(line)
	if stripped == "" || strings.HasPrefix(stripped, "#") {
		return "", "", false, nil
	}
	if !strings.Contains(stripped, "=") {
		return "", "", false, fmt.Errorf("malformed TOML line in [[hooks]]: %s", line)
	}
	parts := strings.SplitN(stripped, "=", 2)
	key := strings.TrimSpace(parts[0])
	val := strings.TrimSpace(parts[1])
	if key == "" {
		return "", "", false, fmt.Errorf("empty key in [[hooks]]: %s", line)
	}
	if key == "event" || key == "command" {
		s, err := parseTOMLString(val)
		if err != nil {
			return "", "", false, err
		}
		return key, s, true, nil
	}
	return key, val, true, nil
}

func isHooksHeader(stripped string) bool {
	rest := strings.TrimSpace(stripped[len("[[hooks]]"):])
	return stripped == "[[hooks]]" || strings.HasPrefix(rest, "#")
}

func parseHookFragment(text string) ([]hookBlock, error) {
	var blocks []hookBlock
	var current *hookBlock
	for _, rawLine := range strings.Split(text, "\n") {
		stripped := strings.TrimSpace(rawLine)
		if stripped == "" || strings.HasPrefix(stripped, "#") {
			if current != nil {
				current.lines = append(current.lines, rawLine)
			}
			continue
		}
		if isHooksHeader(stripped) {
			if current != nil {
				blocks = append(blocks, *current)
			}
			current = &hookBlock{lines: []string{"[[hooks]]"}}
			continue
		}
		if current == nil {
			return nil, fmt.Errorf("unexpected content outside [[hooks]] in kimi-hooks.toml: %s", rawLine)
		}
		key, val, ok, err := parseHookKV(rawLine)
		if err != nil {
			return nil, err
		}
		if ok {
			if key == "event" {
				current.event = val
			} else if key == "command" {
				current.command = val
			}
		}
		current.lines = append(current.lines, rawLine)
	}
	if current != nil {
		blocks = append(blocks, *current)
	}
	if len(blocks) == 0 {
		return nil, errors.New("kimi-hooks.toml contains no [[hooks]] blocks")
	}
	for i := range blocks {
		if blocks[i].event == "" || blocks[i].command == "" {
			return nil, errors.New("each [[hooks]] block in kimi-hooks.toml must define non-empty event and command")
		}
		for len(blocks[i].lines) > 0 && strings.TrimSpace(blocks[i].lines[len(blocks[i].lines)-1]) == "" {
			blocks[i].lines = blocks[i].lines[:len(blocks[i].lines)-1]
		}
	}
	return blocks, nil
}

// configSegment is either a verbatim line run ("raw") or one [[hooks]] block.
type configSegment struct {
	hook    bool
	lines   []string
	event   string
	command string
}

func parseConfigSegments(text string) ([]configSegment, error) {
	var segments []configSegment
	var currentRaw []string
	var currentHook *configSegment
	for _, rawLine := range strings.Split(text, "\n") {
		stripped := strings.TrimSpace(rawLine)
		if strings.HasPrefix(stripped, "[") {
			if currentHook != nil {
				segments = append(segments, *currentHook)
				currentHook = nil
			}
			if isHooksHeader(stripped) {
				if len(currentRaw) > 0 {
					segments = append(segments, configSegment{lines: currentRaw})
					currentRaw = nil
				}
				currentHook = &configSegment{hook: true, lines: []string{rawLine}}
				continue
			}
		}
		if currentHook != nil {
			if stripped != "" && !strings.HasPrefix(stripped, "#") {
				key, val, ok, err := parseHookKV(rawLine)
				if err != nil {
					return nil, err
				}
				if ok {
					if key == "event" {
						currentHook.event = val
					} else if key == "command" {
						currentHook.command = val
					}
				}
			}
			currentHook.lines = append(currentHook.lines, rawLine)
		} else {
			currentRaw = append(currentRaw, rawLine)
		}
	}
	if currentHook != nil {
		segments = append(segments, *currentHook)
	}
	if len(currentRaw) > 0 {
		segments = append(segments, configSegment{lines: currentRaw})
	}
	return segments, nil
}

func mergeKimiHooks(home string, fragments []string, replaceCommands []string, backup string) (string, error) {
	if len(fragments) == 0 && len(replaceCommands) == 0 {
		return backup, nil
	}
	configRel := ".kimi-code/config.toml"
	if err := checkParents(home, configRel); err != nil {
		return backup, err
	}
	configPath := filepath.Join(home, filepath.FromSlash(configRel))
	if info, err := os.Stat(configPath); err == nil && info.IsDir() {
		return backup, fmt.Errorf("destination is not a file: %s", configPath)
	}
	if len(fragments) == 0 && !fileExists(configPath) {
		return backup, nil
	}

	var fragmentBlocks []hookBlock
	for _, text := range fragments {
		blocks, err := parseHookFragment(text)
		if err != nil {
			return backup, err
		}
		fragmentBlocks = append(fragmentBlocks, blocks...)
	}

	var oldBytes []byte
	if fileExists(configPath) {
		var err error
		oldBytes, err = os.ReadFile(configPath)
		if err != nil {
			return backup, err
		}
	}
	var segments []configSegment
	if len(oldBytes) > 0 {
		var err error
		segments, err = parseConfigSegments(string(oldBytes))
		if err != nil {
			return backup, err
		}
	}

	replaceSet := map[string]bool{}
	for _, cmd := range replaceCommands {
		replaceSet[cmd] = true
	}
	var kept [][]string
	existingPairs := map[string]bool{}
	removedAny := false
	for _, seg := range segments {
		if seg.hook {
			if seg.command != "" && replaceSet[seg.command] {
				removedAny = true
				continue
			}
			if seg.event != "" && seg.command != "" {
				existingPairs[seg.event+"\x00"+seg.command] = true
			}
			kept = append(kept, seg.lines)
		} else {
			kept = append(kept, seg.lines)
		}
	}

	var added [][]string
	for _, block := range fragmentBlocks {
		pair := block.event + "\x00" + block.command
		if existingPairs[pair] {
			continue
		}
		existingPairs[pair] = true
		added = append(added, block.lines)
	}

	if !removedAny && len(added) == 0 {
		return backup, nil
	}

	var out []string
	for _, lines := range kept {
		out = append(out, lines...)
	}
	for _, blockLines := range added {
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, blockLines...)
	}
	newText := strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
	if newText == string(oldBytes) {
		return backup, nil
	}

	if fileExists(configPath) {
		if backup == "" {
			var err error
			backup, err = newBackupDir(home)
			if err != nil {
				return backup, err
			}
		}
		if err := backupFileTo(backup, configPath, configRel); err != nil {
			return backup, err
		}
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(configPath); err == nil {
		mode = info.Mode().Perm()
	}
	if err := writeAtomic(configPath, []byte(newText), mode); err != nil {
		return backup, err
	}
	fmt.Printf("merged hooks: %s\n", configPath)
	return backup, nil
}

func backupFileTo(backupDir, src, relative string) error {
	dest := filepath.Join(backupDir, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	info, _ := os.Stat(src)
	mode := os.FileMode(0o644)
	if info != nil {
		mode = info.Mode().Perm()
	}
	return writeAtomic(dest, data, mode)
}

// SortTargets is a helper for stable reporting (unused by core flow).
func SortTargets(changes []Change) {
	sort.Slice(changes, func(i, j int) bool { return changes[i].Target < changes[j].Target })
}
