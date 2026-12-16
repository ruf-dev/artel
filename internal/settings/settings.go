package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultServerURL = "https://artel.redsock.ru"
	FilePerm         = 0o600
	DirPerm          = 0o700
)

type Server struct {
	URL     string `json:"url"`
	Token   string `json:"token"`
	Harness string `json:"harness,omitempty"`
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
	ref = strings.TrimSpace(ref)
	if u, err := url.Parse(ref); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		if u.Path == "" || u.Path == "/" {
			return u.Host
		}
	}
	return strings.TrimRight(ref, "/")
}

// ResolveKey returns the stored map key for ref; empty ref means the default server.
func (s *Settings) ResolveKey(ref string) (string, error) {
	if ref == "" {
		ref = s.DefaultServer
	}
	if ref == "" {
		return "", errors.New("no server: run `artel login` first")
	}
	if _, ok := s.Servers[ref]; ok {
		return ref, nil
	}
	key := ServerKey(ref)
	if _, ok := s.Servers[key]; ok {
		return key, nil
	}
	wantURL := NormalizeURL(ref)
	for k, srv := range s.Servers {
		if NormalizeURL(k) == wantURL || NormalizeURL(srv.URL) == wantURL {
			return k, nil
		}
	}
	return "", fmt.Errorf("server %q is not logged in; run `artel login --server-url %s`", ref, ref)
}

// Resolve returns the server entry for ref; empty ref means the default server.
func (s *Settings) Resolve(ref string) (Server, error) {
	key, err := s.ResolveKey(ref)
	if err != nil {
		return Server{}, err
	}
	return s.Servers[key], nil
}

// SetDefault marks ref (name or URL) as the default server.
func (s *Settings) SetDefault(ref string) error {
	key, err := s.ResolveKey(ref)
	if err != nil {
		return err
	}
	s.DefaultServer = key
	return nil
}

// SetHarness records the installed harness name for the server identified by ref.
func (s *Settings) SetHarness(ref, name string) error {
	key, err := s.ResolveKey(ref)
	if err != nil {
		return err
	}
	srv := s.Servers[key]
	srv.Harness = name
	s.Servers[key] = srv
	return nil
}

// NormalizeURL returns ref as an https URL without a trailing slash.
func NormalizeURL(ref string) string {
	ref = strings.TrimRight(strings.TrimSpace(ref), "/")
	if !strings.HasPrefix(ref, "http://") && !strings.HasPrefix(ref, "https://") {
		return "https://" + ref
	}
	return ref
}
