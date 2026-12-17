package harness

import (
	"strings"
	"testing"
)

func slimLikeComposition() Composition {
	text := "# Quiz rules\n"
	return Composition{
		Version: 1,
		Blocks: []Block{
			{Id: "workflow", Name: "Workflow", Sources: []string{".profiles/general/workflow.md"}, Order: 10},
			{Id: "inline", Name: "Inline", Text: &text, Order: 20},
		},
		Profiles: []string{
			".profiles/general/workflow.md",
			".profiles/common/20-architecture.md",
			".machine-facts/machine-facts.md",
			".profiles/head/main.md",
			".skills/mr-review/grafana_link.py",
		},
		ProfileTargets: map[string]string{
			".profiles/head/main.md": ".agents/HEAD.md",
		},
		Skills:  []string{".skills/planner-slim/SKILL.md", ".skills/pbr-slim/SKILL.md"},
		Hooks:   []string{".hooks/slim/notify-mac.py"},
		Configs: []string{".configs/slim/kimi-hooks.toml", ".configs/kimi-code.config.toml"},
		ConfigTargets: map[string]string{
			".configs/kimi-code.config.toml": ".kimi-code/config.toml",
		},
	}
}

func TestSyncFiles_MapsSlimLikeComposition(t *testing.T) {
	t.Parallel()

	files, err := SyncFiles(slimLikeComposition())
	if err != nil {
		t.Fatal(err)
	}

	bySource := map[string]string{}
	for _, f := range files {
		bySource[f.Source] = f.Target
	}

	want := map[string]string{
		".profiles/general/workflow.md":       ".agents/profiles/general/workflow.md",
		".profiles/common/20-architecture.md": ".agents/profiles/common/20-architecture.md",
		".machine-facts/machine-facts.md":     ".agents/.machine-facts/machine-facts.md",
		".skills/planner-slim/SKILL.md":       ".agents/skills/planner-slim/SKILL.md",
		".skills/pbr-slim/SKILL.md":           ".agents/skills/pbr-slim/SKILL.md",
		".hooks/slim/notify-mac.py":           ".kimi-code/hooks/slim/notify-mac.py",
		".configs/slim/kimi-hooks.toml":       ".agents/configs/slim/kimi-hooks.toml",
		".configs/kimi-code.config.toml":      ".kimi-code/config.toml",
		".profiles/head/main.md":              ".agents/HEAD.md",
		".skills/mr-review/grafana_link.py":   ".agents/skills/mr-review/grafana_link.py",
		"composition":                         ".agents/AGENTS.md",
	}
	for source, target := range want {
		if bySource[source] != target {
			t.Errorf("source %s: got %q, want %q", source, bySource[source], target)
		}
	}
}

func TestSyncFiles_RejectsBadSources(t *testing.T) {
	t.Parallel()

	cases := []Composition{
		{Version: 1, Profiles: []string{"notes/plain.md"}},
		{Version: 1, Skills: []string{".skills/no-md-extension"}},
		{Version: 1, Hooks: []string{"hooks/x.py"}},
		{Version: 1, Configs: []string{".configs"}},
		{Version: 0, Profiles: []string{".profiles/a.md"}},
	}
	for i, c := range cases {
		if _, err := SyncFiles(c); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
}

func TestSyncFiles_RejectsEscapingTargets(t *testing.T) {
	t.Parallel()

	c := Composition{
		Version:        1,
		Profiles:       []string{".profiles/a.md"},
		ProfileTargets: map[string]string{".profiles/a.md": "../outside.md"},
	}
	if _, err := SyncFiles(c); err == nil {
		t.Fatal("expected error for escaping profileTargets override")
	}
}

func TestMaterialize_JoinsAgentsMdBlockTextAndSources(t *testing.T) {
	t.Parallel()

	c := slimLikeComposition()
	sources := map[string]string{".profiles/general/workflow.md": "# Workflow\n\n- rule one"}

	got := Materialize(c, sources)
	want := "# Workflow\n\n- rule one\n\n# Quiz rules\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBlockSources_DistinctInOrder(t *testing.T) {
	t.Parallel()

	c := Composition{Blocks: []Block{
		{Sources: []string{"b.md", "a.md"}},
		{Sources: []string{"b.md", "c.md"}},
	}}
	got := BlockSources(c)
	want := []string{"b.md", "a.md", "c.md"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v, want %v", got, want)
	}
}
