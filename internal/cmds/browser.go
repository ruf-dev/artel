package cmds

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ruf-dev/artel/internal/browserhub"
)

const browserGuide = `artel browser — persistent jlesage/firefox containers (label artel.browser=true), with VNC, noVNC, and WebDriver BiDi. Firefox 160 removed CDP; /json/* returns 404.

Commands:
  create <name> [--window-size WxH] [--remote-debugging] [--http] [--viewer browser|vnc] [--open] [fingerprint flags] [--json]
  list [--json]
  get <name> [--json]
  set <name> [--name <name>] [fingerprint flags] [--json]
  view <name> [--browser|--vnc]
  open <name> <url>
  eval <name> --js '<code>' [--context <id>]
  screenshot <name> [--out <file.png>] [--crop X,Y,W,H] [--scale <factor>]
  clipboard get <name>
  clipboard set <name> [--text <s>] (or stdin)

Fingerprint flags: --user-agent <ua>, --language <lang>, --resist-fingerprinting[=bool], --fingerprinting-protection[=bool], --disable-webgl[=bool], --window-size <WxH>.
BiDi is enabled by default for new browsers.

BiDi: get <name> --json will report bidi_url and bidi_port for the local helper daemon on 127.0.0.1, which accepts the Host header. The handshake is GET on the BiDi path, not POST. Firefox allows at most one active BiDi session; closing the WebSocket alone may not end it. CLI commands reuse the daemon's managed session. External clients should finish with session.end; prefer CLI open/eval/screenshot for safe session handling. Proven methods: browsingContext.getTree, browsingContext.create, browsingContext.navigate (wait:'complete'), script.evaluate (target:{context}, awaitPromise:true), browsingContext.captureScreenshot. Responses use {type:'success',id,result}.

Clipboard: use clipboard get/set for UTF-8 and Cyrillic. Classic VNC RFB cut-text is Latin-1 only, causing ? on copy out and mojibake on paste. navigator.clipboard.readText/writeText via BiDi fails with NotAllowedError without user activation. noVNC Sync with Host Clipboard requires a secure context (HTTPS or localhost) and browser Clipboard permission; if denied or reset to prompt, noVNC disables host_clipboard_sync. For remote access from a Mac, use an HTTPS URL or ssh -N -L 5800:127.0.0.1:5800 user@host and open http(s)://localhost:5800. Native VNC also works via ssh -L, with ASCII-only classic cut text. CLI clipboard get/set works independently of the Clipboard API.

noVNC uses HTTPS by default (SECURE_CONNECTION=1), with a self-signed certificate or custom certificates in /config/certs. Use the URL from view or get. --http switches to plain HTTP on 127.0.0.1.
`

func browserHelp(command string) {
	if command == "" {
		fmt.Print(browserGuide)
		return
	}
	switch command {
	case "create":
		fmt.Println("Usage: artel browser create <name> [--window-size WxH] [--remote-debugging] [--http] [--viewer browser|vnc] [--open] [fingerprint flags] [--json]\nFingerprint flags: --user-agent <ua> --language <lang> --resist-fingerprinting[=bool] --fingerprinting-protection[=bool] --disable-webgl[=bool]")
	case "list":
		fmt.Println("Usage: artel browser list [--json]")
	case "get":
		fmt.Println("Usage: artel browser get <name> [--json]")
	case "set":
		fmt.Println("Usage: artel browser set <name> [--name <name>] [--user-agent <ua>] [--language <lang>] [--resist-fingerprinting=bool] [--fingerprinting-protection=bool] [--disable-webgl=bool] [--window-size WxH] [--json]")
	case "open":
		fmt.Println("Usage: artel browser open <name> <url> [--json]")
	case "eval":
		fmt.Println("Usage: artel browser eval <name> --js <code> [--context <id>]")
	case "screenshot":
		fmt.Println("Usage: artel browser screenshot <name> [--out <file.png>] [--crop X,Y,W,H] [--scale <factor>] [--json]; default: screenshot-<name>.png")
	case "clipboard":
		fmt.Println("Usage: artel browser clipboard get <name> | set <name> [--text <text>]")
	case "view":
		fmt.Println("Usage: artel browser view <name> [--browser|--vnc]")
	}
}

func Browser(args []string) error {
	if len(args) == 0 {
		browserHelp("")
		return errors.New("usage: artel browser <command>")
	}
	if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		browserHelp("")
		return nil
	}
	for _, arg := range args[1:] {
		if arg == "--" {
			break
		}
		if arg == "--help" || arg == "-h" {
			switch args[0] {
			case "create", "list", "get", "set", "view", "open", "eval", "screenshot", "clipboard":
				browserHelp(args[0])
				return nil
			}
		}
	}
	switch args[0] {
	case "__daemon":
		if len(args) != 2 {
			return errors.New("daemon requires container id")
		}
		return browserhub.RunDaemon(args[1])
	case "open", "eval", "screenshot", "clipboard":
		return browserControl(args[0], args[1:])
	case "view":
		return browserView(args[1:])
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
	printBrowserEndpoints(b)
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
	remote := fs.Bool("remote-debugging", false, "enable BiDi")
	http := fs.Bool("http", false, "serve noVNC over HTTP")
	viewer := fs.String("viewer", "", "viewer: browser or vnc")
	open := fs.Bool("open", false, "open viewer")
	asJson := fs.Bool("json", false, "output as JSON")

	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		browserHelp("create")
		return errors.New("browser create requires a name")
	}
	if *viewer != "" && *viewer != "browser" && *viewer != "vnc" {
		return fmt.Errorf("invalid viewer %q: use browser or vnc", *viewer)
	}
	windowSizeSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "window-size" {
			windowSizeSet = true
		}
	})
	if windowSizeSet {
		_, _, err = browserhub.ValidateWindowSize(*windowSize)
		if err != nil {
			return err
		}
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

	name := pos[0]
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	opts := browserhub.CreateOptions{Http: *http, RemoteDebugging: *remote, WindowSize: *windowSize}
	b, _, err := browserhub.Create(ctx, name, patch, opts)
	if err != nil {
		return err
	}
	if *asJson {
		err = printJson(b)
	} else {
		fmt.Printf("Name: %s\nContainer ID: %s\n", b.Name, b.ContainerId)
		printBrowserEndpoints(*b)
	}
	if err != nil {
		return err
	}
	if *open || *viewer != "" {
		return viewBrowser(*b, *viewer, !*asJson)
	}
	return nil
}

func browserView(args []string) error {
	fs := flag.NewFlagSet("browser view", flag.ContinueOnError)
	browser := fs.Bool("browser", false, "open noVNC")
	vnc := fs.Bool("vnc", false, "open VNC")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || (*browser && *vnc) {
		return errors.New("usage: artel browser view <name> [--browser|--vnc]")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	b, err := browserhub.Get(ctx, pos[0])
	if err != nil {
		return err
	}
	viewer := "browser"
	if *vnc {
		viewer = "vnc"
	}
	return viewBrowser(b, viewer, true)
}

func viewBrowser(b browserhub.Browser, viewer string, print bool) error {
	if !b.IsRunning {
		return errors.New("browser container is not running")
	}
	url := b.NoVncUrl
	if viewer == "vnc" {
		url = b.VncUrl
	}
	if url == "" {
		return errors.New("browser viewer URL is unavailable")
	}
	if print {
		fmt.Println(url)
		if viewer == "vnc" && b.VncPassword != "" {
			fmt.Printf("VNC password: %s\n", b.VncPassword)
		}
	}
	return openBrowser(url)
}

func printBrowserEndpoints(b browserhub.Browser) {
	if b.VncUrl != "" {
		fmt.Printf("VNC: %s\n", b.VncUrl)
	}
	if b.VncPassword != "" {
		fmt.Printf("VNC password: %s\n", b.VncPassword)
	}
	if b.NoVncUrl != "" {
		fmt.Printf("noVNC: %s\n", b.NoVncUrl)
	}
	if b.BidiUrl != "" {
		fmt.Printf("BiDi: %s\n", b.BidiUrl)
	}
	if b.BidiPort != "" {
		fmt.Printf("BiDi port: %s\n", b.BidiPort)
	}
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
