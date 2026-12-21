package browserhub

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"
)

var browserNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)

func Create(ctx context.Context, name string, patch Patch) (*Browser, string, error) {
	store, err := LoadStore()
	if err != nil {
		return nil, "", err
	}
	out, err := runDocker(ctx, "", "ps", "-a", "--format", "{{.Names}}")
	if err != nil {
		return nil, "", err
	}
	names := make(map[string]bool)
	for _, n := range strings.Split(out, "\n") {
		names[n] = true
	}
	for _, s := range store.Browsers {
		if s.Name != "" {
			names[s.Name] = true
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
	out, err = runDocker(ctx, "", "run", "-d", "--name", name, "--label", "artel.browser=true", "-e", "VNC_PASSWORD="+password.String(), "-p", "127.0.0.1::5900", "-v", volume+":/config", "-v", volume+":/profile", "jlesage/firefox")
	if err != nil {
		return nil, "", fmt.Errorf("create browser container: %w", err)
	}
	id := strings.TrimSpace(out)
	if id == "" {
		return nil, "", fmt.Errorf("create browser container: empty container id")
	}
	readyCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var c Container
	for {
		c, err = InspectContainer(readyCtx, id)
		if err == nil && c.Running {
			_, execErr := runDocker(readyCtx, "", "exec", id, "true")
			if execErr == nil {
				prof := strings.TrimRight(c.ProfileDir, "/")
				if prof == "" {
					prof = "/profile"
				}
				check := "[ -f " + shellQuote(prof+"/profile/prefs.js") + " ] || ls -d " + shellQuote(prof+"/profile") + "/*.default* >/dev/null 2>&1"
				_, err = runDocker(readyCtx, "", "exec", id, "sh", "-c", check)
				if err == nil {
					break
				}
			}
		}
		select {
		case <-readyCtx.Done():
			logs, logErr := runDocker(ctx, "", "logs", "--tail", "50", id)
			if logErr != nil {
				logs = logErr.Error()
			}
			return nil, "", fmt.Errorf("browser container %s did not become ready: %w; logs: %s", id, readyCtx.Err(), strings.TrimSpace(logs))
		case <-time.After(time.Second):
		}
	}
	_, err = runDocker(ctx, password.String(), "exec", "-i", id, "sh", "-c", "umask 077; cat > /profile/.vncpass.txt")
	if err != nil {
		return nil, "", fmt.Errorf("write VNC password: %w", err)
	}
	settings := Settings{ContainerId: c.Id, Name: name}
	patch.Name = nil
	settings, _ = ApplyPatch(settings, patch)
	err = WriteUserJs(ctx, c.Id, c.ProfileDir, GenerateUserJs(settings.Fingerprint))
	if err != nil {
		return nil, "", err
	}
	store.Browsers[c.Id] = settings
	err = store.Save()
	if err != nil {
		return nil, "", err
	}
	b := mergeBrowser(c, settings, true)
	return &b, password.String(), nil
}
