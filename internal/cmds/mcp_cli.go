package cmds

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ruf-dev/artel/internal/settings"
)

func Mcp(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: artel mcp list [--server <name>] [--tool <name>] | artel mcp call <tool> [json_args] [--server <name>]")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "list":
		return mcpList(rest)
	case "call":
		return mcpCallCmd(rest)
	default:
		return fmt.Errorf("unknown mcp subcommand %q (expected list or call)", sub)
	}
}

func mcpList(args []string) error {
	fs := flag.NewFlagSet("mcp list", flag.ContinueOnError)
	serverRef := serverRefFlag(fs)
	toolFilter := fs.String("tool", "", "print only the tool with this name")
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(positionals) != 0 {
		return errors.New("usage: artel mcp list [--server <name>] [--tool <name>]")
	}
	srv, err := resolveMcpServer(*serverRef)
	if err != nil {
		return err
	}
	return runMcpList(context.Background(), srv, *toolFilter, os.Stdout)
}

func mcpCallCmd(args []string) error {
	fs := flag.NewFlagSet("mcp call", flag.ContinueOnError)
	serverRef := serverRefFlag(fs)
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(positionals) < 1 || len(positionals) > 2 {
		return errors.New("usage: artel mcp call <tool> [json_args] [--server <name>]")
	}
	srv, err := resolveMcpServer(*serverRef)
	if err != nil {
		return err
	}
	var stdin io.Reader = strings.NewReader("")
	if info, statErr := os.Stdin.Stat(); statErr == nil && info.Mode()&os.ModeCharDevice == 0 {
		stdin = os.Stdin
	}
	return runMcpCall(context.Background(), srv, positionals, stdin, os.Stdout, os.Stderr)
}

func resolveMcpServer(serverRef string) (settings.Server, error) {
	s, err := settings.Load()
	if err != nil {
		return settings.Server{}, err
	}
	return s.Resolve(serverRef)
}

func runMcpList(ctx context.Context, srv settings.Server, toolFilter string, stdout io.Writer) error {
	sess := newMcpSession(srv)
	if err := sess.connect(ctx); err != nil {
		return err
	}
	raw, err := sess.rpc(ctx, "tools/list", map[string]any{})
	if err != nil {
		return err
	}
	if toolFilter == "" {
		_, err = fmt.Fprintln(stdout, compactJSON(raw))
		return err
	}
	var list struct {
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("parse tools/list result: %w", err)
	}
	for _, tool := range list.Tools {
		var meta struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(tool, &meta) == nil && meta.Name == toolFilter {
			_, err = fmt.Fprintln(stdout, compactJSON(tool))
			return err
		}
	}
	return fmt.Errorf("tool %q is not in tools/list; non-favorite tools are discoverable via `artel mcp call list_connection_tools '{\"connection\":\"trello\"}'`", toolFilter)
}

func runMcpCall(ctx context.Context, srv settings.Server, positionals []string, stdin io.Reader, stdout, stderr io.Writer) error {
	toolName := positionals[0]
	rawArgs := ""
	if len(positionals) == 2 {
		rawArgs = positionals[1]
	} else {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return fmt.Errorf("read arguments from stdin: %w", err)
		}
		rawArgs = string(data)
	}
	trimmed := strings.TrimSpace(rawArgs)
	if trimmed == "" || trimmed == "null" {
		trimmed = "{}"
	}
	var arguments map[string]any
	if err := json.Unmarshal([]byte(trimmed), &arguments); err != nil {
		return fmt.Errorf("arguments must be a JSON object: %w", err)
	}
	if arguments == nil {
		arguments = map[string]any{}
	}

	sess := newMcpSession(srv)
	if err := sess.connect(ctx); err != nil {
		return err
	}
	raw, err := sess.rpc(ctx, "tools/call", map[string]any{
		"name":      toolName,
		"arguments": arguments,
	})
	if err != nil {
		return err
	}
	var result struct {
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("parse tools/call result: %w", err)
	}
	if result.IsError {
		_, _ = fmt.Fprintln(stderr, compactJSON(raw))
		return fmt.Errorf("tool %s returned isError", toolName)
	}
	_, err = fmt.Fprintln(stdout, compactJSON(raw))
	return err
}

func compactJSON(raw json.RawMessage) string {
	var buf bytes.Buffer
	if json.Compact(&buf, raw) != nil {
		return string(raw)
	}
	return buf.String()
}
