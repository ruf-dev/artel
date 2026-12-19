package cmds

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ruf-dev/artel/internal/settings"
)

const mcpProtocolVersion = "2025-03-26"

type mcpSession struct {
	srv       settings.Server
	sessionID string
	client    *http.Client
	nextID    int
}

func newMcpSession(srv settings.Server) *mcpSession {
	return &mcpSession{
		srv:    srv,
		client: &http.Client{Timeout: 120 * time.Second},
	}
}

func (s *mcpSession) connect(ctx context.Context) error {
	_, err := s.rpc(ctx, "initialize", map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "artel-cli",
			"version": Version,
		},
	})
	if err != nil {
		return fmt.Errorf("mcp initialize: %w", err)
	}
	if err := s.notify(ctx, "notifications/initialized"); err != nil {
		return fmt.Errorf("mcp initialized notification: %w", err)
	}
	return nil
}

func (s *mcpSession) notify(ctx context.Context, method string) error {
	_, _, err := s.do(ctx, map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	})
	return err
}

func (s *mcpSession) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	s.nextID++
	id := s.nextID
	raw, _, err := s.do(ctx, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("%s: empty response from server", method)
	}
	var msg struct {
		ID     *int            `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, fmt.Errorf("%s: parse JSON-RPC response: %w", method, err)
	}
	if msg.Error != nil {
		return nil, fmt.Errorf("%s: JSON-RPC error %d: %s", method, msg.Error.Code, msg.Error.Message)
	}
	if msg.Result == nil {
		return nil, fmt.Errorf("%s: response has neither result nor error", method)
	}
	return msg.Result, nil
}

func (s *mcpSession) do(ctx context.Context, payload map[string]any) (json.RawMessage, http.Header, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.srv.URL+"/mcp", bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+s.srv.Token)
	if s.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", s.sessionID)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		s.sessionID = sid
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return nil, nil, fmt.Errorf("HTTP %s: %s", resp.Status, firstLine(data))
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, resp.Header, nil
	}
	raw, err := extractJSONMessage(data, resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, nil, err
	}
	return raw, resp.Header, nil
}

func extractJSONMessage(data []byte, contentType string) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, nil
	}
	if strings.HasPrefix(contentType, "text/event-stream") || trimmed[0] != '{' {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "" || payload == "[DONE]" {
				continue
			}
			var candidate map[string]json.RawMessage
			if json.Unmarshal([]byte(payload), &candidate) == nil {
				if _, ok := candidate["method"]; ok {
					continue
				}
				return json.RawMessage(payload), nil
			}
		}
	}
	return json.RawMessage(trimmed), nil
}
