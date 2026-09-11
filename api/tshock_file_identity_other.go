//go:build !linux && !windows

package api

func tshockSQLiteFileIdentity(string) (string, bool, error) {
	return "", false, nil
}

func tshockFileLinkCount(string) (uint64, bool, error) {
	return 0, false, nil
}
