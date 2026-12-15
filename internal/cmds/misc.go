package cmds

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"

	"github.com/ruf-dev/artel/internal/settings"
)

// Version is injected at build time via -ldflags (goreleaser sets it).
var Version = "dev"

// serverRefFlag adds a standard --server flag to a FlagSet. The value is a
// server name as shown by `artel server list`; URLs belong on setup commands
// (`artel login --server-url`, `artel server default <url>`).
func serverRefFlag(fs *flag.FlagSet) *string {
	return fs.String("server", "", "server name (default: the default server)")
}

// Logout implements `artel logout` — removes the stored token for a server.
func Logout(args []string) error {
	fs := flag.NewFlagSet("logout", flag.ExitOnError)
	serverRef := serverRefFlag(fs)
	fs.Parse(args)

	s, err := settings.Load()
	if err != nil {
		return err
	}
	ref := *serverRef
	if ref == "" {
		ref = s.DefaultServer
	}
	if _, ok := s.Servers[ref]; !ok {
		return fmt.Errorf("server %q is not logged in", ref)
	}
	delete(s.Servers, ref)
	if s.DefaultServer == ref {
		s.DefaultServer = ""
		for key := range s.Servers {
			s.DefaultServer = key
			break
		}
	}
	if err := s.Save(); err != nil {
		return err
	}
	fmt.Printf("Logged out of %s.\n", ref)
	return nil
}

// Whoami implements `artel whoami` — pings the MCP endpoint with the stored token.
func Whoami(args []string) error {
	fs := flag.NewFlagSet("whoami", flag.ExitOnError)
	serverRef := serverRefFlag(fs)
	fs.Parse(args)

	s, err := settings.Load()
	if err != nil {
		return err
	}
	srv, err := s.Resolve(*serverRef)
	if err != nil {
		return err
	}

	reqBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{},
	})
	req, err := http.NewRequest("POST", srv.URL+"/mcp", bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+srv.Token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("contact %s: %w", srv.URL, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)

	if resp.StatusCode == http.StatusOK {
		fmt.Printf("Token for %s is valid (server responded %d).\n", srv.URL, resp.StatusCode)
		return nil
	}
	return fmt.Errorf("token for %s rejected: %s: %s", srv.URL, resp.Status, firstLine(data))
}

func firstLine(data []byte) string {
	line := bytes.SplitN(bytes.TrimSpace(data), []byte("\n"), 2)[0]
	if len(line) > 200 {
		line = line[:200]
	}
	return string(line)
}

// Server implements `artel server list|default`.
func Server(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: artel server <list|default> [url]")
	}
	s, err := settings.Load()
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		if len(s.Servers) == 0 {
			fmt.Println("No servers. Run `artel login`.")
			return nil
		}
		for key, srv := range s.Servers {
			mark := "  "
			if key == s.DefaultServer {
				mark = "* "
			}
			fmt.Printf("%s%s (%s)\n", mark, key, srv.URL)
		}
		return nil
	case "default":
		if len(args) != 2 {
			return fmt.Errorf("usage: artel server default <url>")
		}
		ref := settings.ServerKey(args[1])
		if _, ok := s.Servers[ref]; !ok {
			return fmt.Errorf("server %q is not logged in", ref)
		}
		s.DefaultServer = ref
		if err := s.Save(); err != nil {
			return err
		}
		fmt.Printf("Default server: %s\n", ref)
		return nil
	default:
		return fmt.Errorf("unknown server command %q: use list or default", args[0])
	}
}
