package fileops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

func transfer(ctx context.Context, source, destination string, info fs.FileInfo, move bool) (result Result, operationErr error) {
	if err := requireVacant(destination); err != nil {
		return result, err
	}
	root, err := os.OpenRoot(filepath.Dir(source))
	if err != nil {
		return result, err
	}
	defer root.Close()
	stage, err := os.MkdirTemp(filepath.Dir(destination), ".xfolder-copy-")
	if err != nil {
		return result, err
	}
	stageInfo, err := os.Lstat(stage)
	if err != nil {
		return Result{StagePath: stage}, fmt.Errorf("could not inspect temporary copy at %s: %w", stage, err)
	}
	defer func() {
		if err := removeStage(stage, stageInfo); err != nil {
			result.StagePath = stage
			operationErr = errors.Join(operationErr, fmt.Errorf("could not clean temporary copy at %s: %w", stage, err))
		}
	}()

	item := filepath.Base(source)
	payload := filepath.Join(stage, "item")
	copier := treeCopier{ctx: ctx, source: root, stage: stageInfo, buffer: make([]byte, 256*1024)}
	if err := copier.copy(item, payload, info); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	materialized, err := os.Lstat(payload)
	if err != nil {
		return result, err
	}
	if err := renameExclusive(payload, destination); err != nil {
		return result, err
	}
	result.Destination = destination
	if move {
		// The original can carry metadata the portable copy cannot reproduce.
		// Keep it on its original volume so a move never discards that data.
		result.RecoveryPath, err = retainOriginal(source, info)
		if err != nil {
			return result, fmt.Errorf("destination was copied; moving the original into recovery failed: %w", err)
		}
		retained := Result{}
		retained.remember(source, result.RecoveryPath, info)
		if retained.Undo != nil {
			result.remember("", destination, materialized)
			if result.Undo != nil {
				result.Undo.Retained = retained.Undo
			}
		}
	} else {
		result.remember("", destination, materialized)
	}
	return result, nil
}

func retainOriginal(source string, info fs.FileInfo) (string, error) {
	current, err := os.Lstat(source)
	if err != nil {
		return "", err
	}
	if !unchanged(info, current) {
		return "", ErrSourceChanged
	}
	recovery, err := os.MkdirTemp(filepath.Dir(source), ".xfolder-recovery-")
	if err != nil {
		return "", err
	}
	kept := filepath.Join(recovery, filepath.Base(source))
	if err := renameExclusive(source, kept); err != nil {
		return "", errors.Join(err, os.Remove(recovery))
	}
	parked, err := os.Lstat(kept)
	if err == nil && unchanged(info, parked) {
		return kept, nil
	}
	if restoreErr := renameExclusive(kept, source); restoreErr != nil {
		return kept, errors.Join(ErrSourceChanged, err, restoreErr)
	}
	return "", errors.Join(ErrSourceChanged, err, os.Remove(recovery))
}

type treeCopier struct {
	ctx    context.Context
	source *os.Root
	stage  fs.FileInfo
	buffer []byte
}

func (c *treeCopier) copy(name, destination string, expected fs.FileInfo) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	info, err := c.source.Lstat(name)
	if err != nil {
		return err
	}
	if !unchanged(expected, info) {
		return fmt.Errorf("%w: %s", ErrSourceChanged, name)
	}
	if os.SameFile(c.stage, info) {
		return errors.New("destination is inside the source folder")
	}
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := c.source.Readlink(name)
		if err != nil {
			return err
		}
		current, err := c.source.Lstat(name)
		if err != nil || !unchanged(info, current) {
			return ErrSourceChanged
		}
		return os.Symlink(link, destination)
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported item %q", name)
	}
	input, err := c.source.Open(name)
	if err != nil {
		return err
	}
	defer input.Close()
	opened, err := input.Stat()
	if err != nil {
		return err
	}
	if !unchanged(info, opened) {
		return fmt.Errorf("%w: %s", ErrSourceChanged, name)
	}
	if info.IsDir() {
		children, err := input.ReadDir(-1)
		if err != nil {
			return err
		}
		if err := os.Mkdir(destination, 0o700); err != nil {
			return err
		}
		for _, child := range children {
			childInfo, err := child.Info()
			if err != nil {
				return err
			}
			if err := c.copy(filepath.Join(name, child.Name()), filepath.Join(destination, child.Name()), childInfo); err != nil {
				return err
			}
		}
		output, err := os.Open(destination)
		if err != nil {
			return err
		}
		if err := errors.Join(copyExtendedMetadata(c.ctx, input, output), output.Close()); err != nil {
			return err
		}
	} else if err := c.copyFile(input, destination, info.Size()); err != nil {
		return err
	}
	current, err := c.source.Lstat(name)
	if err != nil {
		return err
	}
	if !unchanged(info, current) {
		return fmt.Errorf("%w: %s", ErrSourceChanged, name)
	}
	if err := os.Chtimes(destination, info.ModTime(), info.ModTime()); err != nil {
		return err
	}
	if err := os.Chmod(destination, info.Mode().Perm()); err != nil {
		return err
	}
	return copyAccessControl(input, destination)
}

func (c *treeCopier) copyFile(input *os.File, destination string, expectedSize int64) (writeErr error) {
	output, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { writeErr = errors.Join(writeErr, output.Close()) }()
	written, err := io.CopyBuffer(output, cancellableReader{ctx: c.ctx, input: input}, c.buffer)
	if err != nil {
		return err
	}
	if written != expectedSize {
		return fmt.Errorf("%w: copied %d bytes, expected %d", ErrSourceChanged, written, expectedSize)
	}
	if err := copyExtendedMetadata(c.ctx, input, output); err != nil {
		return err
	}
	return output.Sync()
}

type cancellableReader struct {
	ctx   context.Context
	input io.Reader
}

func (r cancellableReader) Read(bytes []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.input.Read(bytes)
}

func unchanged(first, current fs.FileInfo) bool {
	return os.SameFile(first, current) && first.Mode() == current.Mode() &&
		first.ModTime().Equal(current.ModTime()) && (first.IsDir() || first.Size() == current.Size())
}

func removeStage(path string, expected fs.FileInfo) error {
	current, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !current.IsDir() || !os.SameFile(expected, current) {
		return errors.New("temporary directory was replaced")
	}
	if err := os.RemoveAll(path); err != nil {
		// A copied read-only folder can prevent removal of incomplete output.
		_ = filepath.WalkDir(path, func(child string, entry fs.DirEntry, err error) error {
			if entry != nil && entry.IsDir() {
				return os.Chmod(child, 0o700)
			}
			return err
		})
		return os.RemoveAll(path)
	}
	return nil
}

func RestoreRetained(ctx context.Context, source, targetDir string, info fs.FileInfo) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	current, err := os.Lstat(source)
	if err != nil {
		return Result{}, err
	}
	if !unchanged(info, current) {
		return Result{}, ErrSourceChanged
	}
	targetDir, err = filepath.EvalSymlinks(targetDir)
	if err != nil {
		return Result{}, err
	}
	if info.IsDir() {
		if err := rejectDescendant(info, targetDir); err != nil {
			return Result{}, err
		}
	}
	destination := filepath.Join(targetDir, filepath.Base(source))
	if err := renameExclusive(source, destination); err == nil {
		return Result{Destination: destination}, nil
	} else if !errors.Is(err, crossDeviceError) {
		return Result{}, err
	}
	result, err := transfer(ctx, source, destination, info, false)
	result.RecoveryPath = source
	return result, err
}
