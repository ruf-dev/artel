package cmds

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/ruf-dev/artel/internal/settings"
)

// mcpCall performs a JSON-RPC tools/call against the server's /mcp endpoint
// and returns the first text content item. It surfaces both JSON-RPC errors
// and tool-level isError results.
func mcpCall(srv settings.Server, toolName string, arguments map[string]any) (string, error) {
	raw, err := mcpCallRaw(srv, toolName, arguments)
	if err != nil {
		return "", err
	}

	var content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(raw), &content); err != nil || len(content) == 0 {
		return raw, nil
	}
	if content[0].Text == "" {
		return raw, nil
	}
	return content[0].Text, nil
}

// mcpCallRaw returns the serialized "content" array of the tool result, so
// callers can handle non-text shapes (e.g. base64 resource blobs) themselves.
func mcpCallRaw(srv settings.Server, toolName string, arguments map[string]any) (string, error) {
	reqBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": arguments,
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
		return "", fmt.Errorf("call %s: %w", toolName, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("call %s: %s: %s", toolName, resp.Status, firstLine(data))
	}

	var rpc struct {
		Result *struct {
			IsError bool `json:"isError"`
			Content []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Resource *struct {
					Blob string `json:"blob"`
				} `json:"resource"`
			} `json:"content"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &rpc); err != nil {
		return "", fmt.Errorf("parse %s response: %w", toolName, err)
	}
	if rpc.Error != nil {
		return "", fmt.Errorf("%s: %s", toolName, rpc.Error.Message)
	}
	if rpc.Result == nil || len(rpc.Result.Content) == 0 {
		return "", fmt.Errorf("%s: empty result: %s", toolName, firstLine(data))
	}
	if rpc.Result.IsError {
		return "", fmt.Errorf("%s: %s", toolName, firstLine([]byte(rpc.Result.Content[0].Text)))
	}
	content, err := json.Marshal(rpc.Result.Content)
	if err != nil {
		return "", fmt.Errorf("marshal %s content: %w", toolName, err)
	}
	return string(content), nil
}

// vaultFileIndex returns path -> last-modified unix ms for every note and
// binary object in the vault via a single list_files MCP call.
func vaultFileIndex(srv settings.Server) (map[string]int64, error) {
	text, err := mcpCall(srv, "list_files", map[string]any{})
	if err != nil {
		return nil, err
	}
	var entries []struct {
		Path  string `json:"path"`
		Mtime int64  `json:"mtime"`
	}
	if err := json.Unmarshal([]byte(text), &entries); err != nil {
		// Some servers wrap the array in an object — try the first JSON array in the text.
		start := strings.Index(text, "[")
		if start < 0 || json.Unmarshal([]byte(text[start:]), &entries) != nil {
			return nil, fmt.Errorf("parse list_files result: %w", err)
		}
	}
	out := make(map[string]int64, len(entries))
	for _, e := range entries {
		out[e.Path] = e.Mtime
	}
	return out, nil
}

// vaultFilePaths returns all paths from the vault via the list_files MCP tool.
func vaultFilePaths(srv settings.Server) ([]string, error) {
	index, err := vaultFileIndex(srv)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(index))
	for path := range index {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths, nil
}
