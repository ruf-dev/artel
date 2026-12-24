package browserhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

type Container struct {
	Id         string
	Name       string
	State      string
	Running    bool
	Display    string
	ProfileDir string
	VncPort    string
	NoVncPort  string
	Secure     bool
}

type PortBinding struct {
	HostIp   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

func VncPortFromPorts(ports map[string][]PortBinding) string {
	return PortFromPorts(ports, "5900/tcp")
}

func PortFromPorts(ports map[string][]PortBinding, port string) string {
	isDigits := func(s string) bool {
		if s == "" {
			return false
		}
		for _, r := range s {
			if r < '0' || r > '9' {
				return false
			}
		}
		return true
	}
	bindings := ports[port]
	for _, b := range bindings {
		if b.HostIp == "127.0.0.1" && isDigits(b.HostPort) {
			return b.HostPort
		}
	}
	for _, b := range bindings {
		if isDigits(b.HostPort) {
			return b.HostPort
		}
	}
	return ""
}

func runDocker(ctx context.Context, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("docker CLI not found in PATH")
		}
		if msg != "" {
			return "", fmt.Errorf("docker %s: %s", args[0], msg)
		}
		return "", fmt.Errorf("docker %s: %w", args[0], err)
	}
	if args[0] == "logs" {
		return stdout.String() + stderr.String(), nil
	}
	return stdout.String(), nil
}

func ListContainers(ctx context.Context) ([]Container, error) {
	out, err := runDocker(ctx, "", "ps", "-a", "--no-trunc", "--filter", "label=artel.browser=true", "--format", "{{.ID}}\t{{.Names}}\t{{.State}}")
	if err != nil {
		return nil, err
	}
	var containers []Container
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		containers = append(containers, Container{
			Id:      parts[0],
			Name:    parts[1],
			State:   parts[2],
			Running: parts[2] == "running",
		})
	}
	return containers, nil
}

func InspectContainer(ctx context.Context, ref string) (Container, error) {
	out, err := runDocker(ctx, "", "inspect", ref)
	if err != nil {
		return Container{}, err
	}
	var raw []struct {
		Id    string `json:"Id"`
		Name  string `json:"Name"`
		State struct {
			Status  string `json:"Status"`
			Running bool   `json:"Running"`
		} `json:"State"`
		Config struct {
			Env []string `json:"Env"`
		} `json:"Config"`
		Mounts []struct {
			Destination string `json:"Destination"`
		} `json:"Mounts"`
		NetworkSettings struct {
			Ports map[string][]PortBinding `json:"Ports"`
		} `json:"NetworkSettings"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil || len(raw) == 0 {
		return Container{}, fmt.Errorf("inspect container %q: unexpected docker inspect output", ref)
	}
	c := Container{
		Id:         raw[0].Id,
		Name:       strings.TrimPrefix(raw[0].Name, "/"),
		State:      raw[0].State.Status,
		Running:    raw[0].State.Running,
		ProfileDir: "/profile",
		Display:    ":0",
		VncPort:    VncPortFromPorts(raw[0].NetworkSettings.Ports),
		NoVncPort:  PortFromPorts(raw[0].NetworkSettings.Ports, "5800/tcp"),
	}
	for _, env := range raw[0].Config.Env {
		if strings.HasPrefix(env, "DISPLAY=") && strings.TrimPrefix(env, "DISPLAY=") != "" {
			c.Display = strings.TrimPrefix(env, "DISPLAY=")
		}
		if env == "SECURE_CONNECTION=1" {
			c.Secure = true
		}
	}
	for _, m := range raw[0].Mounts {
		if m.Destination == "/profile" {
			c.ProfileDir = m.Destination
			break
		}
		if strings.Contains(strings.ToLower(m.Destination), "profile") {
			c.ProfileDir = m.Destination
		}
	}
	return c, nil
}

func WriteUserJs(ctx context.Context, containerId, profileDir, content string) error {
	base := strings.TrimRight(profileDir, "/") + "/profile"
	candidates := shellQuote("/config/profile") + " " + shellQuote(base) + " " + shellQuote("/config/profile") + "/*.default* " + shellQuote(base) + "/*.default*"
	script := "for d in " + candidates + "; do [ -f \"$d/prefs.js\" ] && { echo \"$d\"; exit 0; }; done; " +
		"for d in " + candidates + "; do [ -d \"$d\" ] && { echo \"$d\"; exit 0; }; done; echo " + shellQuote(profileDir)
	resolved, err := runDocker(ctx, "", "exec", containerId, "sh", "-c", script)
	if err != nil {
		return fmt.Errorf("resolve Firefox profile: %w", err)
	}
	profileDir = strings.TrimSpace(resolved)
	path := strings.TrimRight(profileDir, "/") + "/user.js"
	script = fmt.Sprintf("mkdir -p %s && cat > %s", shellQuote(profileDir), shellQuote(path))
	_, err = runDocker(ctx, content, "exec", "-i", containerId, "sh", "-c", script)
	if err != nil {
		return fmt.Errorf("write user.js: %w", err)
	}
	return nil
}

func ReadVncPassword(ctx context.Context, containerId, profileDir string) (string, error) {
	path := strings.TrimRight(profileDir, "/") + "/.vncpass.txt"
	out, err := runDocker(ctx, "", "exec", containerId, "cat", path)
	if err == nil {
		if pass := strings.TrimRight(out, "\r\n"); pass != "" {
			return pass, nil
		}
	}
	out, err = runDocker(ctx, "", "exec", containerId, "printenv", "VNC_PASSWORD")
	if err != nil {
		return "", err
	}
	pass := strings.TrimRight(out, "\r\n")
	if pass == "" {
		return "", errors.New("vnc password is empty")
	}
	return pass, nil
}

func RestartContainer(ctx context.Context, containerId string) error {
	if _, err := runDocker(ctx, "", "restart", containerId); err != nil {
		return fmt.Errorf("restart container: %w", err)
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
