package api

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configurePackageManagerCommand puts the command in its own process group and
// kills the whole group on timeout. apt-get starts dpkg and download methods
// that would otherwise outlive it and keep holding the apt/dpkg locks.
func configurePackageManagerCommand(command *exec.Cmd) {
	if command.Cancel == nil {
		return
	}
	if command.SysProcAttr == nil {
		command.SysProcAttr = &syscall.SysProcAttr{}
	}
	command.SysProcAttr.Setpgid = true
	command.Cancel = func() error {
		if err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL); err != nil {
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}
			return err
		}
		return nil
	}
}
