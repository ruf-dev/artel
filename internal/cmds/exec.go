package cmds

import (
	"context"
	"os/exec"
)

func commandContext(name string, args ...string) *exec.Cmd {
	return exec.CommandContext(context.Background(), name, args...)
}
