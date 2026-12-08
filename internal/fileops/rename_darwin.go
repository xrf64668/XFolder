package fileops

import "golang.org/x/sys/unix"

const crossDeviceError = unix.EXDEV

func renameNoReplace(source, destination string) error {
	return unix.RenamexNp(source, destination, unix.RENAME_EXCL)
}
