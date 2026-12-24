package main

import (
	"fmt"
	"os"

	"github.com/ruf-dev/artel/internal/cmds"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmds.MaybeWarnUpdate()
	var err error
	switch os.Args[1] {
	case "--hub":
		err = cmds.Hub(os.Args[2:])
	case "browser":
		err = cmds.Browser(os.Args[2:])
	case "login":
		err = cmds.Login(os.Args[2:])
	case "logout":
		err = cmds.Logout(os.Args[2:])
	case "whoami":
		err = cmds.Whoami(os.Args[2:])
	case "server":
		err = cmds.Server(os.Args[2:])
	case "harness":
		err = cmds.Harness(os.Args[2:])
	case "mcp":
		err = cmds.Mcp(os.Args[2:])
	case "version":
		fmt.Println("artel", cmds.Version)
	case "self-upgrade":
		err = cmds.SelfUpgrade(os.Args[2:])
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`artel — artel harness CLI

Usage:
  artel --hub [--addr <host:port>]                        start local web hub on 127.0.0.1 and open it in the browser
  artel browser create <name> [--window-size WxH] [--remote-debugging] [--http] [--viewer browser|vnc] [--open] [fingerprint flags] [--json]  create a browser container (jlesage/firefox, random VNC password)
  artel browser list [--json]                             list browser containers (label artel.browser=true)
  artel browser get <container-id-or-name> [--json]        print browser display name + fingerprint settings
  artel browser set <container-id-or-name> [--name <name>] [--user-agent <ua>] [--language <lang>] [--resist-fingerprinting=bool] [--fingerprinting-protection=bool] [--disable-webgl=bool] [--window-size <WxH>] [--json]
  artel browser view <name> [--browser|--vnc]              open a browser viewer
  artel browser open <name> <url>                         open a tab
  artel browser eval <name> --js <code>                    evaluate JavaScript
  artel browser screenshot <name> [--out file.png]        save a screenshot
  artel browser clipboard get|set <name>                   access UTF-8 clipboard
  artel browser help                                      show browser usage guide
  artel login [--server-url <url>] [--name <key-name>]   authorize via browser (default: artel.redsock.ru)
  artel logout [--server <name>]                          remove a stored token
  artel whoami [--server <name>]                          verify the stored token
  artel server list                                       list logged-in servers (* = default)
  artel server set --default <name>                       set the default server
  artel server default <name>                             alias for server set --default
  artel harness list [--server <name>]                    list Harness setups in the vault
  artel harness install <name> [--server <name>] [--yes]  install a Harness setup as symlinks, archiving replaced/unrelated files
  artel harness pull [name] [--server <name>] [--force]   fetch setup + files from the vault (default: installed harness)
  artel harness push [name] [--server <name>] [--force]   upload local files + setup to the vault (default: installed harness)
  artel harness sync [name] [--take-local|--take-vault]  show per-file vault/local divergence (default: installed harness)
  artel mcp list [--server <name>] [--tool <name>]         list MCP tools (or one tool's schema) from the server as JSON
  artel mcp call <tool> [json_args] [--server <name>]      call any MCP tool by name (JSON args or stdin), print raw result JSON
  artel version                                          print version
  artel self-upgrade                                     upgrade to the latest GitHub release (verified by checksum)

Tokens are stored in ~/.artel/settings.json (0600).
`)
}
