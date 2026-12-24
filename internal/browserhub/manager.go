package browserhub

import (
	"context"
	"fmt"
	"strings"
)

type Browser struct {
	ContainerId   string      `json:"container_id"`
	ContainerName string      `json:"container_name"`
	ShortId       string      `json:"short_id"`
	State         string      `json:"state"`
	IsRunning     bool        `json:"is_running"`
	Name          string      `json:"name"`
	Fingerprint   Fingerprint `json:"fingerprint"`
	VncPort       string      `json:"vnc_port,omitempty"`
	VncUrl        string      `json:"vnc_url,omitempty"`
	NoVncPort     string      `json:"no_vnc_port,omitempty"`
	NoVncUrl      string      `json:"no_vnc_url,omitempty"`
	VncPassword   string      `json:"vnc_password,omitempty"`
	BidiUrl       string      `json:"bidi_url,omitempty"`
	BidiPort      string      `json:"bidi_port,omitempty"`
}

func shortId(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func mergeBrowser(c Container, stored Settings, hasStored bool) Browser {
	name := stored.Name
	if !hasStored || name == "" {
		name = c.Name
	}
	b := Browser{
		ContainerId:   c.Id,
		ContainerName: c.Name,
		ShortId:       shortId(c.Id),
		State:         c.State,
		IsRunning:     c.Running,
		Name:          name,
		Fingerprint:   stored.Fingerprint,
		VncPort:       c.VncPort,
		NoVncPort:     c.NoVncPort,
	}
	if c.VncPort != "" {
		b.VncUrl = "vnc://127.0.0.1:" + c.VncPort
	}
	if c.NoVncPort != "" {
		scheme := "http"
		if c.Secure {
			scheme = "https"
		}
		b.NoVncUrl = scheme + "://127.0.0.1:" + c.NoVncPort
	}
	return b
}

func List(ctx context.Context) ([]Browser, error) {
	containers, err := ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	store, err := LoadStore()
	if err != nil {
		return nil, err
	}
	browsers := make([]Browser, 0, len(containers))
	for _, c := range containers {
		c, err = inspectWithProfile(ctx, c)
		if err != nil {
			return nil, err
		}
		s, ok := store.Browsers[c.Id]
		browsers = append(browsers, mergeBrowser(c, s, ok))
	}
	return browsers, nil
}

func resolveContainer(ctx context.Context, ref string) (Container, error) {
	containers, err := ListContainers(ctx)
	if err != nil {
		return Container{}, err
	}
	store, _ := LoadStore()
	var matches []Container
	for _, c := range containers {
		if c.Id == ref || c.Name == ref {
			return inspectWithProfile(ctx, c)
		}
	}
	for _, c := range containers {
		if strings.HasPrefix(c.Id, ref) {
			matches = append(matches, c)
			continue
		}
		if s, ok := store.Browsers[c.Id]; ok && s.Name == ref {
			matches = append(matches, c)
		}
	}
	if len(matches) == 1 {
		return inspectWithProfile(ctx, matches[0])
	}
	if len(matches) > 1 {
		return Container{}, fmt.Errorf("browser reference %q matches %d containers; use container id", ref, len(matches))
	}
	return Container{}, fmt.Errorf("browser container %q not found (expected container with label artel.browser=true)", ref)
}

func inspectWithProfile(ctx context.Context, c Container) (Container, error) {
	ins, err := InspectContainer(ctx, c.Id)
	if err != nil {
		return c, nil
	}
	return ins, nil
}

func Get(ctx context.Context, ref string) (Browser, error) {
	c, err := resolveContainer(ctx, ref)
	if err != nil {
		return Browser{}, err
	}
	store, err := LoadStore()
	if err != nil {
		return Browser{}, err
	}
	s, ok := store.Browsers[c.Id]
	b := mergeBrowser(c, s, ok)
	b.VncPassword, _ = ReadVncPassword(ctx, c.Id, c.ProfileDir)
	if c.Running {
		info, err := EnsureDaemon(ctx, c.Id)
		if err == nil {
			setBidi(&b, info)
		}
	}
	return b, nil
}

// Apply updates stored settings and applies fingerprint changes to the container.
// The bool return reports whether the container was restarted.
func Apply(ctx context.Context, ref string, patch Patch) (Browser, bool, error) {
	c, err := resolveContainer(ctx, ref)
	if err != nil {
		return Browser{}, false, err
	}
	store, err := LoadStore()
	if err != nil {
		return Browser{}, false, err
	}
	prev, ok := store.Browsers[c.Id]
	if !ok {
		prev = Settings{ContainerId: c.Id}
	}
	updated, fpChanged := ApplyPatch(prev, patch)
	updated.ContainerId = c.Id

	if fpChanged {
		content := GenerateUserJs(updated.Fingerprint)
		if err := WriteUserJs(ctx, c.Id, c.ProfileDir, content); err != nil {
			return Browser{}, false, err
		}
	}
	store.Browsers[c.Id] = updated
	if err := store.Save(); err != nil {
		return Browser{}, false, err
	}
	if fpChanged {
		if err := RestartContainer(ctx, c.Id); err != nil {
			return mergeBrowser(c, updated, true), false, err
		}
		c.Running = true
		c.State = "running"
	}
	return mergeBrowser(c, updated, true), fpChanged, nil
}

func setBidi(b *Browser, info DaemonInfo) {
	b.BidiPort = info.BidiPort
	b.BidiUrl = "ws://127.0.0.1:" + info.BidiPort + "/session"
}
