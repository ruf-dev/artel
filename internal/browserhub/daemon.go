package browserhub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

type DaemonInfo struct {
	PID      int    `json:"pid"`
	BidiPort string `json:"bidi_port"`
	HTTPPort string `json:"http_port"`
}

func daemonPaths(id string) (string, string, error) {
	p, err := storePath()
	if err != nil {
		return "", "", err
	}
	dir := filepath.Join(filepath.Dir(p), "daemons")
	if strings.ContainsAny(id, "/\\") || id == "" {
		return "", "", fmt.Errorf("invalid container id")
	}
	return filepath.Join(dir, id+".json"), filepath.Join(dir, id+".log"), nil
}
func healthy(info DaemonInfo) bool {
	client := http.Client{Timeout: 500 * time.Millisecond}
	resp, err := client.Get("http://127.0.0.1:" + info.HTTPPort + "/health")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}
func readDaemon(path string) (DaemonInfo, bool) {
	var info DaemonInfo
	b, err := os.ReadFile(path)
	if err != nil {
		return info, false
	}
	err = json.Unmarshal(b, &info)
	return info, err == nil && healthy(info)
}
func EnsureDaemon(ctx context.Context, id string) (DaemonInfo, error) {
	path, logPath, err := daemonPaths(id)
	if err != nil {
		return DaemonInfo{}, err
	}
	err = os.MkdirAll(filepath.Dir(path), 0700)
	if err != nil {
		return DaemonInfo{}, err
	}
	if info, ok := readDaemon(path); ok {
		return info, nil
	}
	lock := path + ".lock"
	deadline := time.Now().Add(20 * time.Second)
	for {
		err = os.Mkdir(lock, 0700)
		if err == nil {
			break
		}
		if info, ok := readDaemon(path); ok {
			return info, nil
		}
		if time.Now().After(deadline) {
			return DaemonInfo{}, fmt.Errorf("timed out waiting for daemon lock")
		}
		select {
		case <-ctx.Done():
			return DaemonInfo{}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	defer os.Remove(lock)
	if info, ok := readDaemon(path); ok {
		return info, nil
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return DaemonInfo{}, err
	}
	defer log.Close()
	cmd := exec.Command(os.Args[0], "browser", "__daemon", id)
	cmd.Stdout = log
	cmd.Stderr = log
	detach(cmd)
	err = cmd.Start()
	if err != nil {
		return DaemonInfo{}, err
	}
	cmd.Process.Release()
	for time.Now().Before(deadline) {
		if info, ok := readDaemon(path); ok {
			return info, nil
		}
		select {
		case <-ctx.Done():
			return DaemonInfo{}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return DaemonInfo{}, fmt.Errorf("daemon did not start; see %s", logPath)
}
func StopDaemon(id string) error {
	path, _, err := daemonPaths(id)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var info DaemonInfo
	err = json.Unmarshal(b, &info)
	if err != nil {
		return err
	}
	p, err := os.FindProcess(info.PID)
	if err != nil {
		return err
	}
	return p.Signal(os.Interrupt)
}
func rewriteHost(b []byte) []byte {
	lines := strings.Split(string(b), "\r\n")
	for i, line := range lines {
		if strings.HasPrefix(strings.ToLower(line), "host:") {
			lines[i] = "Host: 127.0.0.1:9222"
		}
	}
	return []byte(strings.Join(lines, "\r\n"))
}
func proxyConn(conn net.Conn, id string) {
	defer conn.Close()
	cmd, in, out, err := upstream(id)
	if err != nil {
		return
	}
	defer func() { in.Close(); cmd.Process.Kill(); cmd.Wait() }()
	r := bufio.NewReader(conn)
	var header bytes.Buffer
	for {
		line, e := r.ReadString('\n')
		if e != nil {
			return
		}
		header.WriteString(line)
		if header.Len() > 65536 {
			return
		}
		if line == "\r\n" {
			break
		}
	}
	_, err = in.Write(rewriteHost(header.Bytes()))
	if err != nil {
		return
	}
	done := make(chan bool, 2)
	go func() { io.Copy(in, r); done <- true }()
	go func() { io.Copy(conn, out); done <- false }()
	if <-done {
		writeFrame(in, 1, []byte(`{"id":2147483000,"method":"session.end","params":{}}`))
		time.Sleep(500 * time.Millisecond)
	}
}

type daemonControl struct {
	id     string
	mu     sync.Mutex
	client *bidiClient
	last   string
}

type browserContext struct {
	Context  string           `json:"context"`
	Url      string           `json:"url"`
	Title    string           `json:"title,omitempty"`
	Children []browserContext `json:"children"`
}

type contextNotFoundError struct{ id string }

func (e *contextNotFoundError) Error() string {
	return fmt.Sprintf("context %q not found in current browser tabs (omit --context to use current tab)", e.id)
}

func flattenContexts(roots []browserContext) []browserContext {
	var result []browserContext
	for _, c := range roots {
		children := c.Children
		c.Children = nil
		result = append(result, c)
		result = append(result, flattenContexts(children)...)
	}
	return result
}

func (d *daemonControl) connect() error {
	for attempt := 0; attempt < 2; attempt++ {
		c, err := dialBidi(d.id)
		if err != nil {
			return err
		}
		_, err = c.call("session.new", map[string]any{"capabilities": map[string]any{}})
		if err == nil {
			d.client = c
			return nil
		}
		var bidiErr *bidiError
		active := errors.As(err, &bidiErr) && bidiErr.Code == "session not created" && strings.Contains(bidiErr.Message, "Maximum number")
		c.endAndClose()
		if !active {
			return err
		}
		if attempt == 1 {
			return fmt.Errorf("another BiDi session is active: %w", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("unable to establish BiDi session")
}
func (d *daemonControl) contexts() ([]browserContext, error) {
	raw, err := d.client.call("browsingContext.getTree", map[string]any{})
	if err != nil {
		return nil, err
	}
	var tree struct {
		Contexts []browserContext `json:"contexts"`
	}
	err = json.Unmarshal(raw, &tree)
	if err != nil {
		return nil, err
	}
	return flattenContexts(tree.Contexts), nil
}
func (d *daemonControl) contextId(given string) (string, error) {
	contexts, err := d.contexts()
	if err != nil {
		return "", err
	}
	wanted := given
	if wanted == "" {
		wanted = d.last
	}
	for _, c := range contexts {
		if c.Context == wanted {
			return wanted, nil
		}
	}
	if given != "" {
		return "", &contextNotFoundError{id: given}
	}
	if len(contexts) == 0 {
		return "", fmt.Errorf("no browser context")
	}
	return contexts[len(contexts)-1].Context, nil
}
func (d *daemonControl) operation(kind string, req map[string]string) (json.RawMessage, error) {
	if d.client == nil {
		err := d.connect()
		if err != nil {
			return nil, err
		}
	}
	var id string
	var err error
	if kind == "contexts" {
		contexts, err := d.contexts()
		if err != nil {
			return nil, err
		}
		return json.Marshal(contexts)
	}
	if kind == "open" {
		id = req["context"]
		if id == "" {
			var raw json.RawMessage
			raw, err = d.client.call("browsingContext.create", map[string]any{"type": "tab"})
			if err != nil {
				return nil, err
			}
			var v struct {
				Context string `json:"context"`
			}
			err = json.Unmarshal(raw, &v)
			if err != nil {
				return nil, err
			}
			id = v.Context
		}
		_, err = d.client.call("browsingContext.navigate", map[string]any{"context": id, "url": req["url"], "wait": "complete"})
		if err != nil {
			return nil, err
		}
		d.last = id
		return json.Marshal(map[string]string{"context": id, "url": req["url"]})
	}
	id, err = d.contextId(req["context"])
	if err != nil {
		return nil, err
	}
	d.last = id
	if kind == "eval" {
		return d.client.call("script.evaluate", map[string]any{"expression": req["js"], "target": map[string]string{"context": id}, "awaitPromise": true})
	}
	return d.client.call("browsingContext.captureScreenshot", map[string]string{"context": id})
}
func (d *daemonControl) serveBidi(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Method == "" {
		http.Error(w, "invalid bidi request", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.client == nil {
		if err := d.connect(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	result, err := d.client.call(req.Method, req.Params)
	if err != nil {
		d.client.endAndClose()
		d.client = nil
		if err := d.connect(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		result, err = d.client.call(req.Method, req.Params)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(result)
}

func (d *daemonControl) serve(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimPrefix(r.URL.Path, "/")
	if kind == "bidi" {
		d.serveBidi(w, r)
		return
	}
	req := map[string]string{}
	if kind == "contexts" {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
	} else {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	result, err := d.operation(kind, req)
	var transportErr *bidiTransportError
	var bidiErr *bidiError
	reconnect := errors.As(err, &transportErr) || (errors.As(err, &bidiErr) && bidiErr.Code == "invalid session id")
	if reconnect && d.client != nil {
		d.client.endAndClose()
		d.client = nil
		result, err = d.operation(kind, req)
	}
	if err != nil {
		var missing *contextNotFoundError
		status := http.StatusInternalServerError
		if errors.As(err, &missing) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(result)
}
func RunDaemon(id string) error {
	path, _, err := daemonPaths(id)
	if err != nil {
		return err
	}
	bidi, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer bidi.Close()
	httpListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer httpListener.Close()
	d := &daemonControl{id: id}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
	for _, p := range []string{"/open", "/eval", "/screenshot", "/contexts", "/bidi"} {
		mux.HandleFunc(p, d.serve)
	}
	server := &http.Server{Handler: mux}
	info := DaemonInfo{PID: os.Getpid(), BidiPort: fmt.Sprint(bidi.Addr().(*net.TCPAddr).Port), HTTPPort: fmt.Sprint(httpListener.Addr().(*net.TCPAddr).Port)}
	b, err := json.Marshal(info)
	if err != nil {
		return err
	}
	err = os.WriteFile(path, b, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	go server.Serve(httpListener)
	go func() {
		for {
			c, e := bidi.Accept()
			if e != nil {
				return
			}
			go proxyConn(c, id)
		}
	}()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	<-signals
	bidi.Close()
	server.Close()
	d.mu.Lock()
	if d.client != nil {
		d.client.endAndClose()
	}
	d.mu.Unlock()
	return nil
}
