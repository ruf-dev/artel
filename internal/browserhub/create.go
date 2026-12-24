package browserhub

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var browserNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)

type CreateOptions struct {
	Http            bool
	RemoteDebugging bool
	WindowSize      string
}

func ValidateWindowSize(size string) (string, string, error) {
	parts := strings.Split(size, "x")
	if len(parts) != 2 || !regexp.MustCompile(`^[0-9]+x[0-9]+$`).MatchString(size) {
		return "", "", fmt.Errorf("invalid window size %q: expected positive WxH", size)
	}
	w, err1 := strconv.Atoi(parts[0])
	h, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return "", "", fmt.Errorf("invalid window size %q: expected positive WxH", size)
	}
	return parts[0], parts[1], nil
}

func Create(ctx context.Context, name string, patch Patch, opts CreateOptions) (*Browser, string, error) {
	var width, height string
	if opts.WindowSize != "" {
		var err error
		width, height, err = ValidateWindowSize(opts.WindowSize)
		if err != nil {
			return nil, "", err
		}
	}
	store, err := LoadStore()
	if err != nil {
		return nil, "", err
	}
	out, err := runDocker(ctx, "", "ps", "-a", "--no-trunc", "--format", "{{.ID}}\t{{.Names}}")
	if err != nil {
		return nil, "", err
	}
	names := make(map[string]bool)
	ids := make(map[string]bool)
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) == 2 {
			ids[parts[0]] = true
			names[parts[1]] = true
		}
	}
	for id, settings := range store.Browsers {
		if ids[id] && settings.Name != "" {
			names[settings.Name] = true
		}
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		for n := 1; ; n++ {
			candidate := fmt.Sprintf("firefox-%d", n)
			if !names[candidate] {
				name = candidate
				break
			}
		}
	}
	if !browserNamePattern.MatchString(name) {
		return nil, "", fmt.Errorf("invalid browser name %q", name)
	}
	if names[name] {
		return nil, "", fmt.Errorf("browser name %q already exists", name)
	}
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	var password strings.Builder
	for i := 0; i < 16; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return nil, "", fmt.Errorf("generate VNC password: %w", err)
		}
		password.WriteByte(alphabet[n.Int64()])
	}
	_, err = runDocker(ctx, "", "image", "inspect", "jlesage/firefox")
	if err != nil {
		_, err = runDocker(ctx, "", "pull", "jlesage/firefox")
		if err != nil {
			return nil, "", fmt.Errorf("pull browser image: %w", err)
		}
	}
	volume := "artel-browser-" + name
	args := []string{"run", "-d", "--name", name, "--label", "artel.browser=true", "-e", "VNC_PASSWORD=" + password.String(), "-e", "WEB_HOST_CLIPBOARD_SYNC=1"}
	secure := "1"
	if opts.Http {
		secure = "0"
	}
	args = append(args, "-e", "SECURE_CONNECTION="+secure)
	args = append(args, "-e", "FF_CUSTOM_ARGS=--remote-debugging-port=9222")
	if width != "" {
		args = append(args, "-e", "DISPLAY_WIDTH="+width, "-e", "DISPLAY_HEIGHT="+height)
	}
	args = append(args, "-p", "127.0.0.1::5900", "-p", "127.0.0.1::5800", "-v", volume+":/config", "-v", volume+":/profile", "jlesage/firefox")
	out, err = runDocker(ctx, "", args...)
	if err != nil {
		return nil, "", fmt.Errorf("create browser container: %w", err)
	}
	id := strings.TrimSpace(out)
	if id == "" {
		return nil, "", fmt.Errorf("create browser container: empty container id")
	}
	c, err := waitBrowserReady(ctx, id)
	if err != nil {
		return nil, "", err
	}
	_, installErr := runDocker(ctx, "", "exec", id, "sh", "-c", "command -v xclip >/dev/null 2>&1 || apk add --no-cache xclip")
	if installErr != nil {
		fmt.Fprintf(os.Stderr, "warning: could not install xclip: %v\n", installErr)
	}
	_, err = runDocker(ctx, password.String(), "exec", "-i", id, "sh", "-c", "umask 077; cat > /profile/.vncpass.txt")
	if err != nil {
		return nil, "", fmt.Errorf("write VNC password: %w", err)
	}
	settings := Settings{ContainerId: c.Id, Name: name, Secure: !opts.Http}
	patch.Name = nil
	settings, _ = ApplyPatch(settings, patch)
	err = WriteUserJs(ctx, c.Id, c.ProfileDir, GenerateUserJs(settings.Fingerprint))
	if err != nil {
		return nil, "", err
	}
	err = RestartContainer(ctx, c.Id)
	if err != nil {
		return nil, "", err
	}
	c, err = waitBrowserReady(ctx, c.Id)
	if err != nil {
		return nil, "", err
	}
	store.Browsers[c.Id] = settings
	err = store.Save()
	if err != nil {
		return nil, "", err
	}
	b := mergeBrowser(c, settings, true)
	b.VncPassword = password.String()
	info, daemonErr := EnsureDaemon(ctx, c.Id)
	if daemonErr != nil {
		fmt.Fprintf(os.Stderr, "warning: BiDi daemon: %v\n", daemonErr)
	} else {
		setBidi(&b, info)
	}
	return &b, password.String(), nil
}

func waitBrowserReady(ctx context.Context, id string) (Container, error) {
	readyCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	for {
		c, err := InspectContainer(readyCtx, id)
		if err == nil && c.Running {
			prof := strings.TrimRight(c.ProfileDir, "/")
			if prof == "" {
				prof = "/profile"
			}
			check := "ready=; for d in /config/profile " + shellQuote(prof+"/profile") + " /config/profile/*.default* " + shellQuote(prof+"/profile") + "/*.default*; do if [ -f \"$d/prefs.js\" ] && [ -f \"$d/compatibility.ini\" ]; then ready=1; break; fi; done; [ -n \"$ready\" ] && netstat -tln 2>/dev/null | grep -q '127.0.0.1:9222'"
			_, err = runDocker(readyCtx, "", "exec", id, "sh", "-c", check)
			if err == nil {
				return c, nil
			}
		}
		select {
		case <-readyCtx.Done():
			logs, logErr := runDocker(ctx, "", "logs", "--tail", "50", id)
			if logErr != nil {
				logs = logErr.Error()
			}
			return Container{}, fmt.Errorf("browser container %s did not become ready: %w; logs: %s", id, readyCtx.Err(), strings.TrimSpace(logs))
		case <-time.After(time.Second):
		}
	}
}
