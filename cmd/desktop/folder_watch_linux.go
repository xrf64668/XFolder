package main

import (
	"os"
	"strconv"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"
)

// inotify is not recursive. Register each directory before reading its children,
// sharing one event queue per cached tree and bounding per-process watch usage.
var sizeWatchCount atomic.Int64

type linuxSizeWatch struct {
	fd    int
	count int64
}

func newSizeWatch(path string) sizeWatch {
	var fs unix.Statfs_t
	if unix.Statfs(path, &fs) != nil {
		return nil
	}
	switch fs.Type {
	case unix.NFS_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC, unix.FUSE_SUPER_MAGIC:
		return nil
	}
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil
	}
	return &linuxSizeWatch{fd: fd}
}

func (w *linuxSizeWatch) observe(dir *os.File) bool {
	if sizeWatchCount.Add(1) > 65536 {
		sizeWatchCount.Add(-1)
		return false
	}
	w.count++
	const mask = unix.IN_ATTRIB | unix.IN_CREATE | unix.IN_DELETE | unix.IN_DELETE_SELF |
		unix.IN_MODIFY | unix.IN_MOVE | unix.IN_MOVE_SELF | unix.IN_ONLYDIR
	_, err := unix.InotifyAddWatch(w.fd, "/proc/self/fd/"+strconv.FormatUint(uint64(dir.Fd()), 10), mask)
	return err == nil
}

func (w *linuxSizeWatch) unchanged() bool {
	// A pending event (including queue overflow) or a poll error means a miss.
	n, err := unix.Poll([]unix.PollFd{{Fd: int32(w.fd), Events: unix.POLLIN}}, 0)
	return n == 0 && err == nil
}

func (w *linuxSizeWatch) close() {
	unix.Close(w.fd)
	sizeWatchCount.Add(-w.count)
}

func sizeDirectoryChange(_ *os.File, info os.FileInfo) (int64, bool) {
	return info.Sys().(*syscall.Stat_t).Ctim.Nano(), true
}
