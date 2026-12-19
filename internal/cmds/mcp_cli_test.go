package cmds

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ruf-dev/artel/internal/settings"
)

type mcpStubConfig struct {
	sse          bool
	failTool     string
	rpcErrorTool string
	lastArgs     map[string]any
}

func newMcpStub(t *testing.T, cfg *mcpStubConfig) (*httptest.Server, settings.Server) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     *int           `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		writePayload := func(v map[string]any) {
			b, _ := json.Marshal(v)
			if cfg.sse {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, ": ping\n\nevent: message\ndata: %s\n\n", b)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(b)
		}

		if req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "sess-123")
			writePayload(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": mcpProtocolVersion}})
			return
		}
		if r.Header.Get("Mcp-Session-Id") != "sess-123" {
			http.Error(w, "missing session", http.StatusBadRequest)
			return
		}
		if req.Method == "notifications/initialized" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		switch req.Method {
		case "tools/list":
			writePayload(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{"tools": []map[string]any{
					{"name": "alpha", "inputSchema": map[string]any{"type": "object"}},
					{"name": "beta", "inputSchema": map[string]any{"type": "object"}},
				}},
			})
		case "tools/call":
			name, _ := req.Params["name"].(string)
			cfg.lastArgs, _ = req.Params["arguments"].(map[string]any)
			if name == cfg.rpcErrorTool {
				writePayload(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
				return
			}
			if name == cfg.failTool {
				writePayload(map[string]any{
					"jsonrpc": "2.0", "id": req.ID,
					"result": map[string]any{"isError": true, "content": []map[string]any{{"type": "text", "text": "boom failed"}}},
				})
				return
			}
			writePayload(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{
					"content":           []map[string]any{{"type": "text", "text": "[{\"ok\":true}]"}},
					"structuredContent": map[string]any{"echoTool": name, "args": cfg.lastArgs},
				},
			})
		default:
			http.Error(w, "unexpected method "+req.Method, http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, settings.Server{URL: srv.URL, Token: "test-token"}
}

func TestMcpSessionModes(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"json", "sse"} {
		t.Run(mode, func(t *testing.T) {
			cfg := &mcpStubConfig{sse: mode == "sse"}
			_, srv := newMcpStub(t, cfg)
			got, err := mcpCall(srv, "alpha", map[string]any{"k": "v"})
			if err != nil {
				t.Fatalf("mcpCall: %v", err)
			}
			if got != `[{"ok":true}]` {
				t.Fatalf("mcpCall got %q", got)
			}
			if cfg.lastArgs["k"] != "v" {
				t.Fatalf("server received args %v", cfg.lastArgs)
			}
		})
	}
}

func TestRunMcpList(t *testing.T) {
	t.Parallel()
	_, srv := newMcpStub(t, &mcpStubConfig{})

	var out bytes.Buffer
	if err := runMcpList(context.Background(), srv, "", &out); err != nil {
		t.Fatalf("runMcpList: %v", err)
	}
	if !strings.Contains(out.String(), `"name":"alpha"`) || !strings.Contains(out.String(), `"name":"beta"`) {
		t.Fatalf("unexpected list output: %s", out.String())
	}

	out.Reset()
	if err := runMcpList(context.Background(), srv, "beta", &out); err != nil {
		t.Fatalf("runMcpList --tool: %v", err)
	}
	if strings.Contains(out.String(), `"name":"alpha"`) || !strings.Contains(out.String(), `"name":"beta"`) {
		t.Fatalf("unexpected filtered output: %s", out.String())
	}

	if err := runMcpList(context.Background(), srv, "missing", &out); err == nil {
		t.Fatal("expected error for missing --tool")
	}
}

func TestRunMcpCallInputsAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("positional json", func(t *testing.T) {
		cfg := &mcpStubConfig{}
		_, srv := newMcpStub(t, cfg)
		var stdout, stderr bytes.Buffer
		err := runMcpCall(context.Background(), srv, []string{"roadmap_list", `{"limit":2}`}, strings.NewReader(""), &stdout, &stderr)
		if err != nil {
			t.Fatalf("runMcpCall: %v", err)
		}
		if cfg.lastArgs["limit"] != float64(2) {
			t.Fatalf("args = %v", cfg.lastArgs)
		}
		if !strings.Contains(stdout.String(), `"structuredContent"`) {
			t.Fatalf("stdout = %s", stdout.String())
		}
	})

	t.Run("stdin json and default", func(t *testing.T) {
		cfg := &mcpStubConfig{}
		_, srv := newMcpStub(t, cfg)
		var stdout, stderr bytes.Buffer
		if err := runMcpCall(context.Background(), srv, []string{"alpha"}, strings.NewReader(`{"a":"b"}`), &stdout, &stderr); err != nil {
			t.Fatalf("stdin: %v", err)
		}
		if cfg.lastArgs["a"] != "b" {
			t.Fatalf("stdin args = %v", cfg.lastArgs)
		}
		stdout.Reset()
		if err := runMcpCall(context.Background(), srv, []string{"alpha"}, strings.NewReader("  \n"), &stdout, &stderr); err != nil {
			t.Fatalf("empty stdin: %v", err)
		}
		if len(cfg.lastArgs) != 0 {
			t.Fatalf("expected empty args, got %v", cfg.lastArgs)
		}
	})

	t.Run("non object args rejected", func(t *testing.T) {
		_, srv := newMcpStub(t, &mcpStubConfig{})
		var stdout, stderr bytes.Buffer
		err := runMcpCall(context.Background(), srv, []string{"alpha", `[1,2]`}, strings.NewReader(""), &stdout, &stderr)
		if err == nil {
			t.Fatal("expected error for array args")
		}
	})

	t.Run("isError goes to stderr not stdout", func(t *testing.T) {
		_, srv := newMcpStub(t, &mcpStubConfig{failTool: "broken"})
		var stdout, stderr bytes.Buffer
		err := runMcpCall(context.Background(), srv, []string{"broken", "{}"}, strings.NewReader(""), &stdout, &stderr)
		if err == nil {
			t.Fatal("expected error on isError")
		}
		if stdout.Len() != 0 {
			t.Fatalf("stdout must be empty on error, got %s", stdout.String())
		}
		if !strings.Contains(stderr.String(), "boom failed") {
			t.Fatalf("stderr = %s", stderr.String())
		}
	})

	t.Run("jsonrpc error returns error", func(t *testing.T) {
		_, srv := newMcpStub(t, &mcpStubConfig{rpcErrorTool: "nonexistent_tool"})
		var stdout, stderr bytes.Buffer
		err := runMcpCall(context.Background(), srv, []string{"nonexistent_tool", "{}"}, strings.NewReader(""), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "method not found") {
			t.Fatalf("err = %v", err)
		}
		if stdout.Len() != 0 {
			t.Fatalf("stdout must be empty, got %s", stdout.String())
		}
	})
}
