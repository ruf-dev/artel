// State persistence for harness sync: the fetched setup composition and the
// per-file hashes of the last successful sync, used as the common base for
// three-way divergence detection.
package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// StateDirName is the directory under $HOME where per-setup sync state lives.
const StateDirName = ".artel/harness"

// StateFile is the on-disk shape of state.json.
type StateFile struct {
	// SetupSHA256 is the hash of the setup document at last sync.
	SetupSHA256 string `json:"setup_sha256"`
	// SetupMtime is the vault mtime of the setup document at last sync.
	SetupMtime int64 `json:"setup_mtime,omitempty"`
	// BlockMtimes records the vault mtimes of block source notes baked into
	// the generated agents file at last sync.
	BlockMtimes map[string]int64 `json:"block_mtimes,omitempty"`
	// Files maps home-relative target -> sync record.
	Files map[string]FileState `json:"files"`
}

type FileState struct {
	// Source is the vault path ("composition" for the generated agents file).
	Source string `json:"source"`
	// SHA256 is the content hash of the common base (last synced version).
	SHA256 string `json:"sha256"`
	// Mode is the file mode at last sync (e.g. "0755").
	Mode string `json:"mode,omitempty"`
	// VaultMtime is the vault mtime at which the vault content had hash
	// SHA256. When list_files reports the same mtime, the vault file can be
	// treated as unchanged without a read_file call.
	VaultMtime int64 `json:"vault_mtime,omitempty"`
}

func Sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// StateDir returns the state directory for one server/setup pair.
func StateDir(home, serverKey, setupName string) string {
	return filepath.Join(home, StateDirName, sanitizeKey(serverKey), sanitizeKey(setupName))
}

// SetupPath is the cached composition document path inside the state dir.
func SetupPath(stateDir string) string {
	return filepath.Join(stateDir, "setup.json")
}

func StatePath(stateDir string) string {
	return filepath.Join(stateDir, "state.json")
}

func LoadState(stateDir string) (*StateFile, error) {
	data, err := os.ReadFile(StatePath(stateDir))
	if errors.Is(err, os.ErrNotExist) {
		return &StateFile{Files: map[string]FileState{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read state: %w", err)
	}
	var state StateFile
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("parse state: %w", err)
	}
	if state.Files == nil {
		state.Files = map[string]FileState{}
	}
	return &state, nil
}

func SaveState(stateDir string, state *StateFile) error {
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicFile(StatePath(stateDir), append(data, '\n'), 0o600)
}

// LoadComposition reads the cached setup.json from a state dir.
func LoadComposition(stateDir string) (*Composition, error) {
	data, err := os.ReadFile(SetupPath(stateDir))
	if err != nil {
		return nil, err
	}
	var composition Composition
	if err := json.Unmarshal(data, &composition); err != nil {
		return nil, fmt.Errorf("parse setup.json: %w", err)
	}
	return &composition, nil
}

// SaveComposition caches the setup document in a state dir.
func SaveComposition(stateDir string, raw []byte) error {
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return err
	}
	return writeAtomicFile(SetupPath(stateDir), raw, 0o600)
}

func writeAtomicFile(dest string, content []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".artel-*")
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

// sanitizeKey maps an arbitrary server/setup name to a safe directory name.
func sanitizeKey(name string) string {
	var b []rune
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b = append(b, r)
		default:
			b = append(b, '_')
		}
	}
	if len(b) == 0 {
		return "_"
	}
	return string(b)
}
