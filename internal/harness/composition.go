// Composition and vault↔home target mapping for harness sync — a Go port of the
// server-side compile mapping (internal/service/v1/harness/compile.go). The
// same rules decide which local file a vault source note syncs to.
package harness

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// Composition mirrors the server-side domain.HarnessComposition — the JSON
// content of a .harness/<name>/setup note.
type Composition struct {
	Version             int               `json:"version"`
	Hooks               []string          `json:"hooks,omitempty"`
	ReplaceHookCommands []string          `json:"replaceHookCommands,omitempty"`
	AgentsTarget        string            `json:"agentsTarget,omitempty"`
	SkillsTarget        string            `json:"skillsTarget,omitempty"`
	ProfilesTarget      string            `json:"profilesTarget,omitempty"`
	HooksTarget         string            `json:"hooksTarget,omitempty"`
	ConfigsTarget       string            `json:"configsTarget,omitempty"`
	Skills              []string          `json:"skills,omitempty"`
	Profiles            []string          `json:"profiles,omitempty"`
	ProfileTargets      map[string]string `json:"profileTargets,omitempty"`
	Configs             []string          `json:"configs,omitempty"`
	ConfigTargets       map[string]string `json:"configTargets,omitempty"`
	FileName            string            `json:"fileName,omitempty"`
	Blocks              []Block           `json:"blocks"`
	AgentsMd            string            `json:"agentsMd,omitempty"`
}

type Block struct {
	Id      string   `json:"id"`
	Name    string   `json:"name"`
	Text    *string  `json:"text,omitempty"`
	Sources []string `json:"sources"`
	Labels  []string `json:"labels"`
	Order   int64    `json:"order"`
}

// SyncFile is one vault↔local pair: Source is the vault path ("composition"
// marks the generated agents file), Target is home-relative.
type SyncFile struct {
	Source string
	Target string
}

var ErrInvalidSource = errors.New("unsupported harness source path")

// SyncFiles computes the synced file set of a composition, in stable order:
// profiles, skills, hooks, configs, then the generated agents file.
func SyncFiles(c Composition) ([]SyncFile, error) {
	if c.Version < 1 {
		return nil, fmt.Errorf("%w: version must be >= 1", ErrInvalidSource)
	}

	profilesTarget := targetDirectory(c.ProfilesTarget, ".agents/profiles")
	skillsTarget := targetDirectory(c.SkillsTarget, ".agents/skills")
	hooksTarget := targetDirectory(c.HooksTarget, ".kimi-code/hooks")
	configsTarget := targetDirectory(c.ConfigsTarget, ".agents/configs")

	fileName := c.FileName
	if fileName == "" {
		fileName = "AGENTS.md"
	}
	if fileName == "." || fileName == ".." || strings.ContainsAny(fileName, "/\\\r\n") {
		return nil, fmt.Errorf("%w: fileName %q", ErrInvalidSource, fileName)
	}
	agentsTarget := c.AgentsTarget
	if agentsTarget == "" {
		agentsTarget = ".agents/" + fileName
	}
	if err := validHomeRelative(agentsTarget); err != nil {
		return nil, err
	}

	var files []SyncFile
	seen := map[string]bool{}

	add := func(source, target string) error {
		if err := validHomeRelative(target); err != nil {
			return err
		}
		key := strings.ToLower(target)
		if seen[key] {
			return nil
		}
		seen[key] = true
		files = append(files, SyncFile{Source: source, Target: target})
		return nil
	}

	for _, profile := range c.Profiles {
		var target string
		switch {
		case strings.HasPrefix(profile, ".profiles/"):
			target = profilesTarget + "/" + strings.TrimPrefix(profile, ".profiles/")
		case strings.HasPrefix(profile, ".machine-facts/"):
			target = ".agents/" + profile
		case strings.HasPrefix(profile, ".skills/"):
			// Auxiliary (non-SKILL.md) skill file synced alongside its skill;
			// profileTargets may still remap it.
			target = skillsTarget + "/" + strings.TrimPrefix(profile, ".skills/")
		default:
			return nil, fmt.Errorf("%w: profile %q", ErrInvalidSource, profile)
		}
		if override := c.ProfileTargets[profile]; override != "" {
			target = override
		}
		if err := add(profile, target); err != nil {
			return nil, err
		}
	}

	for _, skill := range c.Skills {
		if !strings.HasPrefix(skill, ".skills/") || !strings.HasSuffix(skill, ".md") {
			return nil, fmt.Errorf("%w: skill %q", ErrInvalidSource, skill)
		}
		rel := strings.TrimPrefix(skill, ".skills/")
		rel = strings.TrimPrefix(strings.TrimPrefix(rel, "active/"), "library/")
		stem := strings.TrimSuffix(rel, path.Ext(rel))
		if strings.Contains(stem, "/") && strings.EqualFold(path.Base(stem), "skill") {
			stem = path.Dir(stem)
		}
		if err := add(skill, skillsTarget+"/"+stem+"/SKILL.md"); err != nil {
			return nil, err
		}
	}

	for _, hook := range c.Hooks {
		if !strings.HasPrefix(hook, ".hooks/") {
			return nil, fmt.Errorf("%w: hook %q", ErrInvalidSource, hook)
		}
		if err := add(hook, hooksTarget+"/"+strings.TrimPrefix(hook, ".hooks/")); err != nil {
			return nil, err
		}
	}

	for _, config := range c.Configs {
		if !strings.HasPrefix(config, ".configs/") {
			return nil, fmt.Errorf("%w: config %q", ErrInvalidSource, config)
		}
		target := configsTarget + "/" + strings.TrimPrefix(config, ".configs/")
		if override := c.ConfigTargets[config]; override != "" {
			target = override
		}
		if err := add(config, target); err != nil {
			return nil, err
		}
	}

	if err := add("composition", agentsTarget); err != nil {
		return nil, err
	}

	return files, nil
}

// BlockSources returns every distinct source path referenced by blocks, in
// first-reference order. These notes are baked into the agents file rather
// than installed as standalone files.
func BlockSources(c Composition) []string {
	var out []string
	seen := map[string]bool{}
	for _, block := range c.Blocks {
		for _, source := range block.Sources {
			if !seen[source] {
				seen[source] = true
				out = append(out, source)
			}
		}
	}
	return out
}

// Materialize builds the agents file content exactly like the server-side
// build: agentsMd, then each block's text and sources, joined by blank lines.
// sources maps vault path -> content.
func Materialize(c Composition, sources map[string]string) string {
	parts := []string{}
	if c.AgentsMd != "" {
		parts = append(parts, c.AgentsMd)
	}
	for _, block := range c.Blocks {
		if block.Text != nil && *block.Text != "" {
			parts = append(parts, *block.Text)
		}
		for _, source := range block.Sources {
			if text := sources[source]; text != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

func targetDirectory(target, fallback string) string {
	if target == "" {
		return fallback
	}
	return strings.TrimSuffix(target, "/")
}

// validHomeRelative rejects targets that would escape $HOME or land in
// credential-shaped locations — the same discipline as the installer.
func validHomeRelative(target string) error {
	if target == "" || target == "." || strings.ContainsAny(target, "\\\r\n") {
		return fmt.Errorf("%w: target %q", ErrInvalidSource, target)
	}
	if strings.HasPrefix(target, "/") || path.Clean(target) != target {
		return fmt.Errorf("%w: target %q", ErrInvalidSource, target)
	}
	for _, part := range strings.Split(target, "/") {
		lower := strings.ToLower(part)
		if part == ".." ||
			lower == "credentials" || lower == "credential" || lower == "sessions" || lower == "session" ||
			lower == "oauth" || lower == "secrets" || lower == "secret" || lower == ".env" ||
			strings.Contains(lower, "token") || strings.HasSuffix(lower, ".key") {
			return fmt.Errorf("%w: target %q", ErrInvalidSource, target)
		}
	}
	return nil
}
