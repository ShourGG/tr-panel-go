//go:build !linux

package api

import "os/exec"

// configureWorldGenerationCommand keeps exec's default cancellation, which
// kills the started process.
func configureWorldGenerationCommand(_ *exec.Cmd) {}
