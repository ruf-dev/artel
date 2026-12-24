package browserhub

import (
	"strings"
	"testing"
)

func TestGenerateUserJsEscapingAndMappings(t *testing.T) {
	fp := Fingerprint{
		UserAgent:                `Mozilla/5.0 "Quoted" \path`,
		Language:                 "en-US,en;q=0.9",
		ResistFingerprinting:     true,
		FingerprintingProtection: false,
		DisableWebgl:             true,
		WindowSize:               "1440x900",
	}
	got := GenerateUserJs(fp)
	wantLines := []string{
		`user_pref("general.useragent.override", "Mozilla/5.0 \"Quoted\" \\path");`,
		`user_pref("intl.accept_languages", "en-US,en;q=0.9");`,
		`user_pref("intl.locale.requested", "en-US");`,
		`user_pref("privacy.resistFingerprinting", true);`,
		`user_pref("privacy.fingerprintingProtection", false);`,
		`user_pref("webgl.disabled", true);`,
		`user_pref("browser.startup.page", 3);`,
		`user_pref("browser.sessionstore.resume_from_crash", true);`,
		`user_pref("browser.sessionstore.restore_on_demand", false);`,
	}
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != len(wantLines) {
		t.Fatalf("got %d lines (%q), want %d", len(lines), got, len(wantLines))
	}
	for i, want := range wantLines {
		if lines[i] != want {
			t.Errorf("line %d = %q, want %q", i, lines[i], want)
		}
	}
	if strings.Contains(got, "1440") {
		t.Errorf("window_size should not be a user.js pref: %q", got)
	}
}

func TestGenerateUserJsOptionalAndFalseBools(t *testing.T) {
	got := GenerateUserJs(Fingerprint{})
	if !strings.Contains(got, `user_pref("general.useragent.override", "");`) || strings.Contains(got, "intl.") {
		t.Errorf("empty useragent should reset override and empty language should be omitted: %q", got)
	}
	for _, want := range []string{
		`user_pref("privacy.resistFingerprinting", false);`,
		`user_pref("privacy.fingerprintingProtection", false);`,
		`user_pref("webgl.disabled", false);`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}

	got = GenerateUserJs(Fingerprint{Language: "  de-DE , de;q=0.9"})
	if !strings.Contains(got, `user_pref("intl.locale.requested", "de-DE");`) {
		t.Errorf("expected trimmed locale tag, got %q", got)
	}
}

func TestEscapeNewlines(t *testing.T) {
	if got := escapePrefValue("a\"b\\c\nd"); got != `a\"b\\c\nd` {
		t.Errorf("escapePrefValue = %q", got)
	}
}

func TestApplyPatchPartialAndFingerprintDetection(t *testing.T) {
	base := Settings{
		ContainerId: "abc123",
		Name:        "Original",
		Fingerprint: Fingerprint{UserAgent: "UA1", Language: "en-US", WindowSize: "1280x720", DisableWebgl: true},
	}
	newName := "Renamed"
	onlyName, fpChanged := ApplyPatch(base, Patch{Name: &newName})
	if fpChanged {
		t.Fatal("pure display-name change must not report fingerprint change")
	}
	if onlyName.Name != "Renamed" || onlyName.Fingerprint != base.Fingerprint {
		t.Errorf("unexpected merge result: %+v", onlyName)
	}

	ua := ""
	patch, fpChanged := ApplyPatch(onlyName, Patch{UserAgent: &ua, ResistFingerprinting: boolPtr(true)})
	if !fpChanged {
		t.Fatal("user_agent clear should report fingerprint change")
	}
	if patch.Fingerprint.UserAgent != "" || !patch.Fingerprint.ResistFingerprinting {
		t.Errorf("explicit empty/false values should apply: %+v", patch.Fingerprint)
	}
	if patch.Fingerprint.Language != "en-US" || patch.Fingerprint.WindowSize != "1280x720" || !patch.Fingerprint.DisableWebgl {
		t.Errorf("unrelated fields must stay untouched: %+v", patch.Fingerprint)
	}

	_, fpChanged = ApplyPatch(patch, Patch{DisableWebgl: boolPtr(true)})
	if fpChanged {
		t.Error("setting field to same value should not trigger restart")
	}
}

func boolPtr(b bool) *bool { return &b }
