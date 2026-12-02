package api

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func configureSteamCMDInitializationCommand(command *exec.Cmd) {
	if command.Cancel == nil {
		return
	}
	if command.SysProcAttr == nil {
		command.SysProcAttr = &syscall.SysProcAttr{}
	}
	command.SysProcAttr.Setpgid = true
	// The Linux launcher waits for the updater. End both before reusing staging.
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
