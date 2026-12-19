package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

type windowsSizeWatch struct{ handle windows.Handle }

func newSizeWatch(path string) sizeWatch {
	root, err := windows.UTF16PtrFromString(filepath.VolumeName(path) + "\\")
	if err != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return nil
	}
	const filter = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE |
		windows.FILE_NOTIFY_CHANGE_ATTRIBUTES | windows.FILE_NOTIFY_CHANGE_SECURITY
	handle, err := windows.FindFirstChangeNotification(path, true, filter)
	if err != nil {
		return nil
	}
	return windowsSizeWatch{handle}
}

func (w windowsSizeWatch) observe(*os.File) bool { return true }
func (w windowsSizeWatch) unchanged() bool {
	status, err := windows.WaitForSingleObject(w.handle, 0)
	return err == nil && status == uint32(windows.WAIT_TIMEOUT)
}
func (w windowsSizeWatch) close() { windows.FindCloseChangeNotification(w.handle) }
