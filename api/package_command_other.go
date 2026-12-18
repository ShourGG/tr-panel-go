//go:build !linux

package api

import "os/exec"

// Package managers are only driven on Linux. Elsewhere the default cancel
// (kill the direct child) applies and WaitDelay bounds the wait for its pipes.
func configurePackageManagerCommand(_ *exec.Cmd) {}
