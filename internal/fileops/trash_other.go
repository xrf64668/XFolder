//go:build !linux && !windows && (!darwin || !cgo)

package fileops

import (
	"errors"
	"io/fs"
)

const SystemTrashAvailable = false

func moveToTrash(_ string, _ fs.FileInfo) (string, error) {
	return "", errors.New("system Trash is unavailable; use the recovery area")
}

func removeTrashInfo(_, _ string) error { return nil }
