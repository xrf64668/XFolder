package main

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func availableBytes(path string) (uint64, error) {
	value, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var free uint64
	err = windows.GetDiskFreeSpaceEx(value, &free, nil, nil)
	return free, err
}

func micaAvailable() bool { return windows.RtlGetVersion().BuildNumber >= 22621 }

func personalLocations(home string) []desktopLocation {
	paths := []desktopLocation{{Name: "主目录", Path: home}}
	for _, folder := range []struct {
		name string
		id   *windows.KNOWNFOLDERID
	}{
		{"桌面", windows.FOLDERID_Desktop}, {"文稿", windows.FOLDERID_Documents}, {"下载", windows.FOLDERID_Downloads},
	} {
		if path, err := windows.KnownFolderPath(folder.id, windows.KF_FLAG_DEFAULT); err == nil {
			paths = append(paths, desktopLocation{Name: folder.name, Path: path})
		}
	}
	return paths
}

func systemVolumes() []desktopLocation {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var paths []desktopLocation
	for bit := uint(0); bit < 26; bit++ {
		if mask&(1<<bit) == 0 {
			continue
		}
		name := fmt.Sprintf("%c:", 'A'+bit)
		path := name + `\`
		pointer, err := windows.UTF16PtrFromString(path)
		if err != nil {
			continue
		}
		kind := windows.GetDriveType(pointer)
		switch kind {
		case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_REMOTE:
		default:
			continue
		}
		var free, total uint64
		network := kind == windows.DRIVE_REMOTE
		if err := windows.GetDiskFreeSpaceEx(pointer, &free, &total, nil); err == nil || network {
			paths = append(paths, desktopLocation{Name: name, Path: path, Total: total, Free: min(free, total),
				Volume: true, Network: network, Unmountable: network})
		}
	}
	return paths
}

func openFile(path string) error {
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

func unmountVolume(path string) error {
	root := strings.TrimSuffix(path, `\`)
	if len(root) != 2 || root[1] != ':' {
		return errors.New("choose a mapped Windows network drive")
	}
	name, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return err
	}
	cancel := windows.NewLazySystemDLL("mpr.dll").NewProc("WNetCancelConnection2W")
	status, _, _ := cancel.Call(uintptr(unsafe.Pointer(name)), 0, 0)
	if status != 0 {
		return fmt.Errorf("could not disconnect %s: %w", root, syscall.Errno(status))
	}
	return nil
}

func mountMappedShare(networkPath string) error {
	name, err := windows.UTF16PtrFromString(networkPath)
	if err != nil {
		return err
	}
	type networkResource struct {
		scope, kind, displayType, usage  uint32
		local, remote, comment, provider *uint16
	}
	resource := networkResource{kind: 1, remote: name}
	buffer := make([]uint16, 1024)
	length := uint32(len(buffer))
	// Let Windows choose a drive letter and show its credential prompt when needed.
	use := windows.NewLazySystemDLL("mpr.dll").NewProc("WNetUseConnectionW")
	status, _, _ := use.Call(0, uintptr(unsafe.Pointer(&resource)), 0, 0, 0x80|0x8,
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&length)), 0)
	if status != 0 {
		return fmt.Errorf("could not map the Windows network share: %w", syscall.Errno(status))
	}
	return nil
}
