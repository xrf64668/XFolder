package fileops

import (
	"fmt"
	"io/fs"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func fileIdentity(path string, info fs.FileInfo) string {
	stat, birth, ok := linuxBirth(path, info)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d", stat.Dev, stat.Ino, birth.Sec, birth.Nsec)
}

func FileCreationTime(path string, info fs.FileInfo) time.Time {
	_, birth, ok := linuxBirth(path, info)
	if !ok {
		return time.Time{}
	}
	return time.Unix(birth.Sec, int64(birth.Nsec))
}

func linuxBirth(path string, info fs.FileInfo) (*syscall.Stat_t, unix.StatxTimestamp, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Ino == 0 {
		return nil, unix.StatxTimestamp{}, false
	}
	var identity unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_INO|unix.STATX_BTIME, &identity); err != nil ||
		identity.Ino != stat.Ino || unix.Mkdev(identity.Dev_major, identity.Dev_minor) != uint64(stat.Dev) ||
		identity.Mask&unix.STATX_BTIME == 0 {
		return nil, unix.StatxTimestamp{}, false
	}
	return stat, identity.Btime, true
}
