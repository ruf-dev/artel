package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	DefaultServerURL = "https://artel.redsock.ru"
	FilePerm         = 0o600
	DirPerm          = 0o700
)

type Server struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

type Settings struct {
	DefaultServer string            `json:"default_server,omitempty"`
	Servers       map[string]Server `json:"servers"`
}

func Path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".artel", "settings.json"), nil
}

func Load() (*Settings, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Settings{Servers: map[string]Server{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if s.Servers == nil {
		s.Servers = map[string]Server{}
	}
	return &s, nil
}

func (s *Settings) Save() error {
	path, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), DirPerm); err != nil {
		return fmt.Errorf("create ~/.artel: %w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode settings: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, FilePerm); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	if err := os.Chmod(tmp, FilePerm); err != nil {
		return fmt.Errorf("chmod settings: %w", err)
	}
	return os.Rename(tmp, path)
}

// ServerKey normalizes a user-supplied server reference (URL or bare host) to a map key.
func ServerKey(ref string) string {
	return ref
}

// Resolve returns the server entry for ref; empty ref means the default server.
func (s *Settings) Resolve(ref string) (Server, error) {
	if ref == "" {
		ref = s.DefaultServer
	}
	if ref == "" {
		return Server{}, errors.New("no server: run `artel login` first")
	}
	srv, ok := s.Servers[ref]
	if !ok {
		return Server{}, fmt.Errorf("server %q is not logged in; run `artel login --server-url %s`", ref, ref)
	}
	return srv, nil
}
