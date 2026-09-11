//go:build windows

package api

import (
	"fmt"
	"os"
	"syscall"
)

func tshockSQLiteFileIdentity(path string) (string, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", true, err
	}
	defer file.Close()
	var information syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &information); err != nil {
		return "", true, err
	}
	return fmt.Sprintf("windows:%08x:%08x%08x", information.VolumeSerialNumber, information.FileIndexHigh, information.FileIndexLow), true, nil
}

func tshockFileLinkCount(path string) (uint64, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, true, err
	}
	defer file.Close()

	var information syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &information); err != nil {
		return 0, true, err
	}
	return uint64(information.NumberOfLinks), true, nil
}
