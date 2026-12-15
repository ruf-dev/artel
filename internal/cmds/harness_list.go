package cmds

import (
	"flag"
	"fmt"
	"strings"

	"github.com/ruf-dev/artel-bin/internal/settings"
)

// HarnessList implements `artel harness list` — lists Harness setups in the
// key's vault by scanning the vault file list for `.harness/*/setup` notes.
func HarnessList(args []string) error {
	fs := flag.NewFlagSet("harness list", flag.ContinueOnError)
	serverRef := serverRefFlag(fs)
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(positionals) != 0 {
		return fmt.Errorf("usage: artel harness list [--server <url>]")
	}

	s, err := settings.Load()
	if err != nil {
		return err
	}
	srv, err := s.Resolve(*serverRef)
	if err != nil {
		return err
	}

	paths, err := vaultFilePaths(srv)
	if err != nil {
		return err
	}

	var names []string
	for _, p := range paths {
		name, ok := harnessSetupName(p)
		if ok {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		fmt.Println("No Harness setups in this vault.")
		return nil
	}
	for _, name := range names {
		fmt.Println(name)
	}
	return nil
}

// harnessSetupName maps a vault path to its setup name: ".harness/setup" is
// the default setup (empty name), ".harness/<name>/setup" a named one.
func harnessSetupName(path string) (string, bool) {
	const prefix = ".harness/"
	name, found := strings.CutPrefix(path, prefix)
	if !found {
		return "", false
	}
	if name == "setup" {
		return "(default)", true
	}
	name, isSetup := strings.CutSuffix(name, "/setup")
	if !isSetup || name == "" || strings.Contains(name, "/") {
		return "", false
	}
	return name, true
}
