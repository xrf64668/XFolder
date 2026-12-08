package browser

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func systemHidden(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Flags&unix.UF_HIDDEN != 0
}
