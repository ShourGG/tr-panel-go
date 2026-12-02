//go:build !linux

package api

import "os/exec"

func configureSteamCMDInitializationCommand(_ *exec.Cmd) {}
