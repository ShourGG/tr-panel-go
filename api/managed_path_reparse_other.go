//go:build !windows

package api

import "os"

func managedPathIsReparsePoint(info os.FileInfo) bool {
	return false
}
