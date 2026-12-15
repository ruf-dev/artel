package cmds

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/ruf-dev/artel-bin/internal/harness"
	"github.com/ruf-dev/artel-bin/internal/settings"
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
	default:
		return fmt.Errorf("unknown harness command %q: use install", args[0])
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
	srv, err := s.Resolve(*serverRef)
	if err != nil {
		return err
	}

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

	manifest, changes, hookFragments, err := harness.Plan(zipPath, home)
	if err != nil {
		return err
	}

	harness.SortTargets(changes)
	harness.Report(changes, home, hookFragments, manifest.ReplaceHookCommands)

	pending := 0
	for _, c := range changes {
		if c.Action != "unchanged" {
			pending++
		}
	}
	if pending == 0 && len(hookFragments) == 0 && len(manifest.ReplaceHookCommands) == 0 {
		fmt.Println("Already installed; no changes.")
		return nil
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

	backup, err := harness.Apply(home, changes, hookFragments, manifest.ReplaceHookCommands)
	if err != nil {
		return fmt.Errorf("install failed: %w", err)
	}
	if backup != "" {
		fmt.Printf("Backups: %s\n", backup)
	}
	return nil
}

// harnessDownloadLink calls the MCP tools/call endpoint for
// get_harness_download_link and returns the one-time URL from its JSON result.
func harnessDownloadLink(srv settings.Server, name string) (string, error) {
	reqBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "get_harness_download_link",
			"arguments": map[string]any{"name": name},
		},
	})
	req, err := http.NewRequest("POST", srv.URL+"/mcp", bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+srv.Token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("request download link: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("request download link: %s: %s", resp.Status, firstLine(data))
	}

	var rpc struct {
		Result *struct {
			IsError bool `json:"isError"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &rpc); err != nil {
		return "", fmt.Errorf("parse download link response: %w", err)
	}
	if rpc.Error != nil {
		return "", fmt.Errorf("get_harness_download_link: %s", rpc.Error.Message)
	}
	if rpc.Result == nil || len(rpc.Result.Content) == 0 {
		return "", fmt.Errorf("get_harness_download_link: empty result: %s", firstLine(data))
	}
	if rpc.Result.IsError {
		return "", fmt.Errorf("get_harness_download_link: %s", firstLine([]byte(rpc.Result.Content[0].Text)))
	}

	var payload struct {
		URL string `json:"url"`
	}
	text := rpc.Result.Content[0].Text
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
