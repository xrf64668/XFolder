package fileops

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func FileCreationTime(_ string, info fs.FileInfo) time.Time {
	stat, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || stat.CreationTime == (syscall.Filetime{}) {
		return time.Time{}
	}
	return time.Unix(0, stat.CreationTime.Nanoseconds())
}

func fileIdentity(path string, info fs.FileInfo) string {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	const flags = windows.FILE_FLAG_BACKUP_SEMANTICS | windows.FILE_FLAG_OPEN_REPARSE_POINT
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, share, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(handle)
	var result windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &result); err != nil {
		return ""
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) || result.FileIndexHigh == 0 && result.FileIndexLow == 0 {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d", result.VolumeSerialNumber, result.FileIndexHigh, result.FileIndexLow, result.CreationTime.Nanoseconds())
}
