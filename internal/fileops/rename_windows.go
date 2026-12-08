package fileops

import (
	"strings"

	"golang.org/x/sys/windows"
)

const crossDeviceError = windows.ERROR_NOT_SAME_DEVICE

func renameNoReplace(source, destination string) error {
	from, err := windows.UTF16PtrFromString(extendedPath(source))
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(extendedPath(destination))
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, 0)
}

func extendedPath(path string) string {
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) {
		return path
	}
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + path[2:]
	}
	return `\\?\` + path
}
