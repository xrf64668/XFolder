package main

import (
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func systemVolumes() []desktopLocation {
	count, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil || count == 0 {
		return nil
	}
	stats := make([]unix.Statfs_t, count+8)
	count, err = unix.Getfsstat(stats, unix.MNT_NOWAIT)
	if err != nil {
		return nil
	}
	locations := make([]desktopLocation, 0)
	for _, stat := range stats[:min(len(stats), count)] {
		path := unix.ByteSliceToString(stat.Mntonname[:])
		if path != "/" && !strings.HasPrefix(path, "/Volumes/") && !networkMount(&stat) {
			continue
		}
		name := filepath.Base(path)
		if path == "/" {
			name = "启动磁盘"
		}
		locations = append(locations, desktopLocation{
			Name: name, Path: path, Total: stat.Blocks * uint64(stat.Bsize), Free: stat.Bavail * uint64(stat.Bsize),
			Volume: true, Unmountable: path != "/", Network: stat.Flags&unix.MNT_LOCAL == 0,
		})
	}
	return locations
}

func networkMount(stat *unix.Statfs_t) bool {
	if stat.Flags&unix.MNT_LOCAL != 0 {
		return false
	}
	switch unix.ByteSliceToString(stat.Fstypename[:]) {
	case "smbfs", "afpfs", "nfs":
		return true
	default:
		return false
	}
}

func unmountVolume(path string) error {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return err
	}
	if networkMount(&stat) {
		return exec.Command("/sbin/umount", path).Run()
	}
	return exec.Command("/usr/sbin/diskutil", "unmount", path).Run()
}
