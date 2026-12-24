package cmds

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/ruf-dev/artel/internal/settings"
)

// Login implements `artel login`: dynamic client registration against the
// server's MCP OAuth endpoints, then a browser consent flow with a localhost
// callback and PKCE code exchange — the same flow Kimi Code uses.
func Login(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	serverURL := fs.String("server-url", settings.DefaultServerURL, "artel server URL")
	name := fs.String("name", "artel-cli", "MCP key name shown in the consent UI")
	fs.Parse(args)

	base := normalizeBase(*serverURL)
	key := settings.ServerKey(*serverURL)

	s, err := settings.Load()
	if err != nil {
		return err
	}
	if _, exists := s.Servers[key]; exists {
		fmt.Printf("Server %q already has a stored token.\n", key)
		fmt.Print("Replace it? [y/N] ")
		var answer string
		fmt.Scanln(&answer)
		if !isYes(answer) {
			fmt.Println("Kept existing token.")
			return nil
		}
	}

	token, err := oauthLogin(base, *name)
	if err != nil {
		return err
	}

	s.Servers[key] = settings.Server{URL: base, Token: token}
	if s.DefaultServer == "" {
		s.DefaultServer = key
	}
	if err := s.Save(); err != nil {
		return err
	}
	fmt.Printf("Logged in to %s (default server: %s). Token stored in ~/.artel/settings.json.\n", base, s.DefaultServer)
	return nil
}

func normalizeBase(ref string) string {
	if !strings.HasPrefix(ref, "http://") && !strings.HasPrefix(ref, "https://") {
		ref = "https://" + ref
	}
	return strings.TrimRight(ref, "/")
}

func isYes(answer string) bool {
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true
	}
	return false
}

func oauthLogin(base, name string) (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("start callback listener: %w", err)
	}
	defer ln.Close()

	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", ln.Addr().(*net.TCPAddr).Port)

	clientID, err := registerClient(base, name, redirectURI)
	if err != nil {
		return "", err
	}

	verifier, challenge, err := pkce()
	if err != nil {
		return "", err
	}
	state := randomString(16)

	authURL := base + "/authorize?" + url.Values{
		"client_id":      {clientID},
		"redirect_uri":   {redirectURI},
		"code_challenge": {challenge},
		"state":          {state},
	}.Encode()

	fmt.Println("Opening browser to authorize artel-cli...")
	fmt.Println("If the browser does not open, visit:")
	fmt.Println()
	fmt.Println("  " + authURL)
	fmt.Println()
	openBrowser(authURL)

	code, err := waitForCode(ln, state)
	if err != nil {
		return "", err
	}

	token, err := exchangeCode(base, clientID, redirectURI, code, verifier)
	if err != nil {
		return "", err
	}
	return token, nil
}

func registerClient(base, name, redirectURI string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"client_name":   name,
		"redirect_uris": []string{redirectURI},
	})
	resp, err := http.Post(base+"/register", "application/json", strings.NewReader(string(body)))
	if err != nil {
		return "", fmt.Errorf("register OAuth client at %s: %w", base, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("register OAuth client: %s: %s", resp.Status, strings.TrimSpace(string(data)))
	}
	var out struct {
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(data, &out); err != nil || out.ClientID == "" {
		return "", fmt.Errorf("register OAuth client: malformed response: %s", strings.TrimSpace(string(data)))
	}
	return out.ClientID, nil
}

func pkce() (verifier, challenge string, err error) {
	v := make([]byte, 32)
	if _, err := rand.Read(v); err != nil {
		return "", "", fmt.Errorf("generate PKCE verifier: %w", err)
	}
	verifier = base64.RawURLEncoding.EncodeToString(v)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// waitForCode serves the one-shot localhost callback until the browser hits
// /callback with a code (or an error) matching our state.
func waitForCode(ln net.Listener, state string) (string, error) {
	type result struct {
		code string
		err  error
	}
	ch := make(chan result, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			return
		}
		if errParam := q.Get("error"); errParam != "" {
			ch <- result{"", fmt.Errorf("authorization failed: %s: %s", errParam, q.Get("error_description"))}
			fmt.Fprintln(w, "Authorization failed, you can close this tab.")
			return
		}
		code := q.Get("code")
		if code == "" {
			http.Error(w, "missing code", http.StatusBadRequest)
			return
		}
		ch <- result{code, nil}
		fmt.Fprintln(w, "Login successful, you can close this tab and return to the terminal.")
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)

	select {
	case res := <-ch:
		srv.Shutdown(context.Background())
		return res.code, res.err
	case <-time.After(5 * time.Minute):
		srv.Shutdown(context.Background())
		return "", errors.New("timed out waiting for authorization (5 minutes)")
	}
}

func exchangeCode(base, clientID, redirectURI, code, verifier string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {clientID},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	resp, err := http.Post(base+"/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("exchange authorization code: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("exchange authorization code: %s: %s", resp.Status, strings.TrimSpace(string(data)))
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(data, &out); err != nil || out.AccessToken == "" {
		return "", fmt.Errorf("exchange authorization code: malformed response: %s", strings.TrimSpace(string(data)))
	}
	return out.AccessToken, nil
}

func openBrowser(target string) error {
	name := "open"
	if runtime.GOOS == "linux" {
		name = "xdg-open"
	}
	cmd := commandContext(name, target)
	err := cmd.Start()
	if err != nil {
		return err
	}
	return cmd.Process.Release()
}

func execCmd(name string, args ...string) {
	cmd := commandContext(name, args...)
	_ = cmd.Start()
	_ = cmd.Process.Release()
}
