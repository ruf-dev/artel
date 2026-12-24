package browserhub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

func control(ctx context.Context, ref, endpoint string, input map[string]string) (json.RawMessage, error) {
	b, err := Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	if !b.IsRunning {
		return nil, fmt.Errorf("browser %s is not running", ref)
	}
	info, err := EnsureDaemon(ctx, b.ContainerId)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://127.0.0.1:"+info.HTTPPort+endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err = io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("browser control: %s", data)
	}
	return data, nil
}
func BrowserOpen(ctx context.Context, ref, url string) (json.RawMessage, error) {
	return control(ctx, ref, "/open", map[string]string{"url": url})
}
func BrowserEval(ctx context.Context, ref, js, id string) (json.RawMessage, error) {
	return control(ctx, ref, "/eval", map[string]string{"js": js, "context": id})
}
func BrowserScreenshot(ctx context.Context, ref, id string) (json.RawMessage, error) {
	return control(ctx, ref, "/screenshot", map[string]string{"context": id})
}
func clipboard(ctx context.Context, ref, text, mode string) (string, error) {
	c, err := resolveContainer(ctx, ref)
	if err != nil {
		return "", err
	}
	if !c.Running {
		return "", fmt.Errorf("browser %s is not running", ref)
	}
	out, err := runDocker(ctx, text, "exec", "-i", "-e", "LC_ALL=C.UTF-8", "-e", "LANG=C.UTF-8", "-e", "DISPLAY="+c.Display, c.Id, "xclip", "-selection", "clipboard", mode)
	if err != nil {
		return "", fmt.Errorf("xclip in %s: %w", ref, err)
	}
	return out, nil
}
func ClipboardGet(ctx context.Context, ref string) (string, error) {
	return clipboard(ctx, ref, "", "-o")
}
func ClipboardSet(ctx context.Context, ref, text string) error {
	_, err := clipboard(ctx, ref, text, "-i")
	return err
}
