package fileops

import "golang.org/x/sys/unix"

const crossDeviceError = unix.EXDEV

func renameNoReplace(source, destination string) error {
	return unix.Renameat2(unix.AT_FDCWD, source, unix.AT_FDCWD, destination, unix.RENAME_NOREPLACE)
}
