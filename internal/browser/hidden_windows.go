package browser

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

func systemHidden(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && stat.FileAttributes&windows.FILE_ATTRIBUTE_HIDDEN != 0
}
