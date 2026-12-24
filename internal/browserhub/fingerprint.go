package browserhub

import (
	"fmt"
	"strings"
)

type Fingerprint struct {
	UserAgent                string `json:"user_agent"`
	Language                 string `json:"language"`
	ResistFingerprinting     bool   `json:"resist_fingerprinting"`
	FingerprintingProtection bool   `json:"fingerprinting_protection"`
	DisableWebgl             bool   `json:"disable_webgl"`
	WindowSize               string `json:"window_size"`
}

type Settings struct {
	ContainerId string      `json:"container_id"`
	Name        string      `json:"name"`
	Secure      bool        `json:"secure,omitempty"`
	Fingerprint Fingerprint `json:"fingerprint"`
}

type Patch struct {
	Name                     *string
	UserAgent                *string
	Language                 *string
	ResistFingerprinting     *bool
	FingerprintingProtection *bool
	DisableWebgl             *bool
	WindowSize               *string
}

func ApplyPatch(s Settings, p Patch) (Settings, bool) {
	before := s.Fingerprint
	if p.Name != nil {
		s.Name = *p.Name
	}
	if p.UserAgent != nil {
		s.Fingerprint.UserAgent = *p.UserAgent
	}
	if p.Language != nil {
		s.Fingerprint.Language = *p.Language
	}
	if p.ResistFingerprinting != nil {
		s.Fingerprint.ResistFingerprinting = *p.ResistFingerprinting
	}
	if p.FingerprintingProtection != nil {
		s.Fingerprint.FingerprintingProtection = *p.FingerprintingProtection
	}
	if p.DisableWebgl != nil {
		s.Fingerprint.DisableWebgl = *p.DisableWebgl
	}
	if p.WindowSize != nil {
		s.Fingerprint.WindowSize = *p.WindowSize
	}
	return s, s.Fingerprint != before
}

func escapePrefValue(v string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`)
	return r.Replace(v)
}

func GenerateUserJs(fp Fingerprint) string {
	var b strings.Builder
	fmt.Fprintf(&b, "user_pref(\"general.useragent.override\", \"%s\");\n", escapePrefValue(fp.UserAgent))
	if fp.Language != "" {
		fmt.Fprintf(&b, "user_pref(\"intl.accept_languages\", \"%s\");\n", escapePrefValue(fp.Language))
		locale := strings.TrimSpace(strings.SplitN(fp.Language, ",", 2)[0])
		if locale != "" {
			fmt.Fprintf(&b, "user_pref(\"intl.locale.requested\", \"%s\");\n", escapePrefValue(locale))
		}
	}
	fmt.Fprintf(&b, "user_pref(\"privacy.resistFingerprinting\", %t);\n", fp.ResistFingerprinting)
	fmt.Fprintf(&b, "user_pref(\"privacy.fingerprintingProtection\", %t);\n", fp.FingerprintingProtection)
	fmt.Fprintf(&b, "user_pref(\"webgl.disabled\", %t);\n", fp.DisableWebgl)
	b.WriteString("user_pref(\"browser.startup.page\", 3);\nuser_pref(\"browser.sessionstore.resume_from_crash\", true);\nuser_pref(\"browser.sessionstore.restore_on_demand\", false);\n")
	return b.String()
}
