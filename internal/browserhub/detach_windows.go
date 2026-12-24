//go:build windows

package browserhub

import "os/exec"

func detach(cmd *exec.Cmd) {}
