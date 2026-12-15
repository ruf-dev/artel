package main

import (
	"fmt"
	"os"

	"github.com/ruf-dev/artel-bin/internal/cmds"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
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
	case "version":
		fmt.Println("artel", cmds.Version)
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
  artel login [--server-url <url>] [--name <key-name>]   authorize via browser (default: artel.redsock.ru)
  artel logout [--server <url>]                          remove a stored token
  artel whoami [--server <url>]                          verify the stored token
  artel server list                                      list logged-in servers (* = default)
  artel server default <url>                             set the default server
  artel harness list [--server <url>]                  list Harness setups in the vault
  artel harness install <name> [--server <url>] [--yes]  download a Harness setup ZIP and install it
  artel version                                          print version

Tokens are stored in ~/.artel/settings.json (0600).
`)
}
