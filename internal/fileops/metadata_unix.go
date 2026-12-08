//go:build darwin || linux

package fileops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func copyExtendedMetadata(ctx context.Context, source, destination *os.File) error {
	src, dst := int(source.Fd()), int(destination.Fd())
	length, err := unix.Flistxattr(src, nil)
	if errors.Is(err, unix.ENOTSUP) || length == 0 && err == nil {
		return nil
	}
	if err != nil {
		return err
	}
	names := make([]byte, length)
	length, err = unix.Flistxattr(src, names)
	if err != nil {
		return err
	}
	for raw := range bytes.SplitSeq(names[:length], []byte{0}) {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := string(raw)
		if !preserveAttribute(name) {
			continue
		}
		count, err := unix.Fgetxattr(src, name, nil)
		if err != nil {
			return fmt.Errorf("read metadata %s: %w", name, err)
		}
		if count > 16<<20 {
			return fmt.Errorf("metadata %s exceeds the copy limit", name)
		}
		value := make([]byte, count)
		count, err = unix.Fgetxattr(src, name, value)
		if err != nil || count > len(value) {
			return fmt.Errorf("read metadata %s: %w", name, errors.Join(err, ErrSourceChanged))
		}
		if err := unix.Fsetxattr(dst, name, value[:count], 0); err != nil {
			return fmt.Errorf("write metadata %s: %w", name, err)
		}
	}
	return nil
}

func copyAccessControl(*os.File, string) error { return nil }
