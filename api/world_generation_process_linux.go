package api

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configureWorldGenerationCommand puts the generator in its own process
// group so ending it also ends launcher children (TerrariaServer is a shell
// wrapper around TerrariaServer.bin.x86_64).
func configureWorldGenerationCommand(command *exec.Cmd) {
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
