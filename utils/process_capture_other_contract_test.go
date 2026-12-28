//go:build !linux

package utils

// helperModeForPlatform runs the Linux-only capture helper modes; there are
// none on other platforms.
func helperModeForPlatform(string) {}
