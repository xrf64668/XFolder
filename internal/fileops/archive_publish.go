package fileops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

type ArchiveDestination struct {
	Directory string                              // Empty uses the archive's parent.
	Folder    *string                             // Optional new or existing child folder.
	Confirm   func(ArchiveConflict) (bool, error) // Nil preserves exclusive extraction.
}

func (dest ArchiveDestination) path() string {
	if dest.Folder != nil {
		return filepath.Join(dest.Directory, *dest.Folder)
	}
	return filepath.Clean(dest.Directory)
}

type ArchiveConflict struct {
	Destination string
	FirstPath   string
	Files       int
}

var ErrArchiveDeclined = errors.New("已取消解压")

type archiveMove struct {
	from, to           string
	incoming, existing os.FileInfo
	backup             string
	installed          bool
}

// Build the whole merge plan before asking. A missing subtree can be moved
// intact. Only descend into real, existing directories on both sides.
func publishArchiveContents(ctx context.Context, stage string, source LocalItem, dest ArchiveDestination) error {
	destination := dest.path()
	conflict := ArchiveConflict{Destination: destination}
	if dest.Folder != nil {
		conflict.FirstPath = destination
	}
	var moves []archiveMove
	parents := make(map[string]os.FileInfo)
	var plan func(string, string) error
	plan = func(from, to string) error {
		parent, err := os.Lstat(to)
		if err != nil {
			return err
		}
		if !parent.IsDir() {
			return fmt.Errorf("目标不是普通文件夹，无法合并：%s: %w", to, os.ErrExist)
		}
		parents[to] = parent
		entries, err := os.ReadDir(from)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			item := archiveMove{from: filepath.Join(from, entry.Name()), to: filepath.Join(to, entry.Name())}
			item.incoming, err = entry.Info()
			if err != nil {
				return err
			}
			existing, err := os.Lstat(item.to)
			if errors.Is(err, os.ErrNotExist) {
				moves = append(moves, item)
				continue
			}
			if err != nil {
				return err
			}
			if dest.Confirm == nil {
				return &os.PathError{Op: "destination", Path: item.to, Err: os.ErrExist}
			}
			if conflict.FirstPath == "" {
				conflict.FirstPath = item.to
			}
			if existing.IsDir() && item.incoming.IsDir() {
				if err := plan(item.from, item.to); err != nil {
					return err
				}
				continue
			}
			bothLinks := existing.Mode()&os.ModeSymlink != 0 && item.incoming.Mode()&os.ModeSymlink != 0
			if !bothLinks && (!existing.Mode().IsRegular() || item.incoming.IsDir()) {
				return fmt.Errorf("同名项目类型不兼容，已保留原项目：%s", item.to)
			}
			if source.Info != nil && os.SameFile(source.Info, existing) {
				return errors.New("不能覆盖正在解压的原压缩包")
			}
			if conflict.Files == 0 {
				conflict.FirstPath = item.to
			}
			conflict.Files++
			item.existing = existing
			moves = append(moves, item)
		}
		return nil
	}
	if err := plan(stage, destination); err != nil {
		return err
	}
	if conflict.FirstPath != "" {
		if err := ctx.Err(); err != nil {
			return err
		}
		if dest.Confirm == nil {
			return os.ErrExist
		}
		ok, err := dest.Confirm(conflict)
		if err != nil {
			return err
		}
		if !ok {
			return ErrArchiveDeclined
		}
		// The dialog may stay open while other programs change the destination.
		for dir, expected := range parents {
			info, err := os.Lstat(dir)
			if err != nil || !unchanged(expected, info) {
				return fmt.Errorf("目标文件夹已变化，请重新解压：%s", dir)
			}
		}
	}
	return installArchiveMoves(ctx, stage, moves, parents)
}

// Keep originals outside the extraction stage so a failed rollback cannot
// discard them when unpackArchive cleans up its temporary files.
func installArchiveMoves(ctx context.Context, stage string, moves []archiveMove, parents map[string]os.FileInfo) (opErr error) {
	var backupDir string
	defer func() {
		if opErr != nil {
			for i := len(moves) - 1; i >= 0; i-- {
				m := moves[i]
				if !m.installed && m.backup == "" {
					continue
				}
				if !sameArchiveParent(m.to, parents) {
					opErr = errors.Join(opErr, fmt.Errorf("目标文件夹已变化，无法回滚：%s", m.to))
					continue
				}
				if m.installed {
					info, err := os.Lstat(m.to)
					if err == nil && unchanged(m.incoming, info) {
						err = renameExclusive(m.to, m.from)
					} else if err == nil {
						err = ErrSourceChanged
					}
					if err != nil && !errors.Is(err, os.ErrNotExist) {
						opErr = errors.Join(opErr, fmt.Errorf("无法撤回 %s: %w", m.to, err))
					}
				}
				if m.backup != "" {
					if err := renameExclusive(m.backup, m.to); err != nil {
						opErr = errors.Join(opErr, fmt.Errorf("原文件保留在 %s: %w", m.backup, err))
					}
				}
			}
		}
		if backupDir != "" {
			var err error
			if opErr == nil {
				err = os.RemoveAll(backupDir)
			} else {
				err = os.Remove(backupDir)
			}
			if err != nil {
				opErr = errors.Join(opErr, fmt.Errorf("解压备份保留在 %s: %w", backupDir, err))
			}
		}
	}()
	for i := range moves {
		if err := ctx.Err(); err != nil {
			return err
		}
		m := &moves[i]
		if !sameArchiveParent(m.to, parents) {
			return fmt.Errorf("目标文件夹已变化，请重新解压：%s", filepath.Dir(m.to))
		}
		if m.existing != nil {
			if backupDir == "" {
				var err error
				backupDir, err = os.MkdirTemp(filepath.Dir(stage), ".xfolder-backup-")
				if err != nil {
					return err
				}
			}
			info, err := os.Lstat(m.to)
			if err != nil || !unchanged(m.existing, info) {
				return fmt.Errorf("同名文件已变化，请重新解压：%s", m.to)
			}
			backup := filepath.Join(backupDir, strconv.Itoa(i))
			if err := renameExclusive(m.to, backup); err != nil {
				return err
			}
			m.backup = backup
			if info, err := os.Lstat(backup); err != nil || !unchanged(m.existing, info) {
				return ErrSourceChanged
			}
		}
		if err := renameExclusive(m.from, m.to); err != nil {
			return err
		}
		m.installed = true
	}
	return ctx.Err()
}

func sameArchiveParent(path string, parents map[string]os.FileInfo) bool {
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir() && os.SameFile(parents[dir], info)
}
