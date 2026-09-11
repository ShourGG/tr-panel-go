//go:build !linux

package api

func managedPathIsMountPoint(string) (bool, error) {
	return false, nil
}
