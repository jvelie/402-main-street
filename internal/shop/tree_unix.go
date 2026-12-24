//go:build unix

package shop

import (
	"os/exec"
	"syscall"
)

// tree is a running command with everything it starts. On Unix a process group holds them together.
type tree struct{ group int }

func startTree(cmd *exec.Cmd) (*tree, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &tree{cmd.Process.Pid}, nil
}

func (t *tree) kill() { _ = syscall.Kill(-t.group, syscall.SIGKILL) }
