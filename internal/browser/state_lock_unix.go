//go:build darwin || linux

package browser

import (
	"golang.org/x/sys/unix"
	"os"
)

func lockState(file *os.File) error {
	for {
		if err := unix.Flock(int(file.Fd()), unix.LOCK_EX); err != unix.EINTR {
			return err
		}
	}
}
