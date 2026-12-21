package cmds

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/ruf-dev/artel/internal/browserhub"
)

func Browser(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: artel browser <list|get|set|create>")
	}
	switch args[0] {
	case "create":
		return browserCreate(args[1:])
	case "list":
		return browserList(args[1:])
	case "get":
		return browserGet(args[1:])
	case "set":
		return browserSet(args[1:])
	default:
		return fmt.Errorf("unknown browser command %q: use list, get, set, or create", args[0])
	}
}

func browserList(args []string) error {
	fs := flag.NewFlagSet("browser list", flag.ContinueOnError)
	asJson := fs.Bool("json", false, "output as JSON")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return errors.New("usage: artel browser list [--json]")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	browsers, err := browserhub.List(ctx)
	if err != nil {
		return err
	}
	if *asJson {
		return printJson(browsers)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tCONTAINER\tID\tSTATUS")
	for _, b := range browsers {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", b.Name, b.ContainerName, b.ShortId, b.State)
	}
	return w.Flush()
}

func browserGet(args []string) error {
	fs := flag.NewFlagSet("browser get", flag.ContinueOnError)
	asJson := fs.Bool("json", false, "output as JSON")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: artel browser get <container-id-or-name> [--json]")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	b, err := browserhub.Get(ctx, pos[0])
	if err != nil {
		return err
	}
	if *asJson {
		return printJson(b)
	}
	printBrowserSettings(b, false)
	return nil
}

func browserSet(args []string) error {
	fs := flag.NewFlagSet("browser set", flag.ContinueOnError)
	name := fs.String("name", "", "display name")
	userAgent := fs.String("user-agent", "", "Firefox general.useragent.override")
	language := fs.String("language", "", "Firefox intl.accept_languages")
	resist := fs.Bool("resist-fingerprinting", false, "Firefox privacy.resistFingerprinting")
	protection := fs.Bool("fingerprinting-protection", false, "Firefox privacy.fingerprintingProtection")
	disableWebgl := fs.Bool("disable-webgl", false, "Firefox webgl.disabled")
	windowSize := fs.String("window-size", "", "window size metadata (e.g. 1440x900)")
	asJson := fs.Bool("json", false, "output as JSON")

	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: artel browser set <container-id-or-name> [--name <name>] [--user-agent <ua>] [--language <lang>] [--resist-fingerprinting=true|false] [--fingerprinting-protection=true|false] [--disable-webgl=true|false] [--window-size <WxH>] [--json]")
	}

	var patch browserhub.Patch
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "name":
			patch.Name = name
		case "user-agent":
			patch.UserAgent = userAgent
		case "language":
			patch.Language = language
		case "resist-fingerprinting":
			patch.ResistFingerprinting = resist
		case "fingerprinting-protection":
			patch.FingerprintingProtection = protection
		case "disable-webgl":
			patch.DisableWebgl = disableWebgl
		case "window-size":
			patch.WindowSize = windowSize
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, restarted, err := browserhub.Apply(ctx, pos[0], patch)
	if err != nil {
		return err
	}
	if *asJson {
		return printJson(b)
	}
	printBrowserSettings(b, restarted)
	return nil
}

func browserCreate(args []string) error {
	fs := flag.NewFlagSet("browser create", flag.ContinueOnError)
	userAgent := fs.String("user-agent", "", "Firefox general.useragent.override")
	language := fs.String("language", "", "Firefox intl.accept_languages")
	resist := fs.Bool("resist-fingerprinting", false, "Firefox privacy.resistFingerprinting")
	protection := fs.Bool("fingerprinting-protection", false, "Firefox privacy.fingerprintingProtection")
	disableWebgl := fs.Bool("disable-webgl", false, "Firefox webgl.disabled")
	windowSize := fs.String("window-size", "", "window size metadata (e.g. 1440x900)")
	asJson := fs.Bool("json", false, "output as JSON")

	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return errors.New("usage: artel browser create [name] [--user-agent <ua>] [--language <lang>] [--resist-fingerprinting=true|false] [--fingerprinting-protection=true|false] [--disable-webgl=true|false] [--window-size <WxH>] [--json]")
	}

	var patch browserhub.Patch
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "user-agent":
			patch.UserAgent = userAgent
		case "language":
			patch.Language = language
		case "resist-fingerprinting":
			patch.ResistFingerprinting = resist
		case "fingerprinting-protection":
			patch.FingerprintingProtection = protection
		case "disable-webgl":
			patch.DisableWebgl = disableWebgl
		case "window-size":
			patch.WindowSize = windowSize
		}
	})

	name := ""
	if len(pos) == 1 {
		name = pos[0]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	b, password, err := browserhub.Create(ctx, name, patch)
	if err != nil {
		return err
	}
	if *asJson {
		result := struct {
			*browserhub.Browser
			VncPassword string `json:"vnc_password"`
		}{b, password}
		return printJson(result)
	}
	fmt.Printf("Name: %s\nContainer ID: %s\nVNC: %s\nVNC password: %s\n", b.Name, b.ContainerId, b.VncUrl, password)
	return nil
}

func printBrowserSettings(b browserhub.Browser, restarted bool) {
	fmt.Printf("Display name: %s\n", b.Name)
	fmt.Printf("Container: %s (%s, %s)\n", b.ContainerName, b.ShortId, b.State)
	fmt.Printf("user_agent: %s\n", b.Fingerprint.UserAgent)
	fmt.Printf("language: %s\n", b.Fingerprint.Language)
	fmt.Printf("resist_fingerprinting: %t\n", b.Fingerprint.ResistFingerprinting)
	fmt.Printf("fingerprinting_protection: %t\n", b.Fingerprint.FingerprintingProtection)
	fmt.Printf("disable_webgl: %t\n", b.Fingerprint.DisableWebgl)
	fmt.Printf("window_size: %s\n", b.Fingerprint.WindowSize)
	if restarted {
		fmt.Println("Fingerprint updated: wrote user.js and restarted container.")
	}
}

func printJson(v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	return nil
}
