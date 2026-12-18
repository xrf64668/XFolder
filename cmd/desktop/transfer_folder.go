package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"xfolder/internal/fileops"
	"xfolder/internal/remote"
)

func transferName(name string) bool {
	return utf8.ValidString(name) && filepath.IsLocal(name) && name != "." && !strings.ContainsAny(name, "/\\\x00")
}

func (j *transferJob) bind(session remote.FileSession, protocol string) {
	j.session, j.protocol = session, protocol
	j.Restart = j.Restart || (j.Upload && !j.Folder && (protocol == "rclone" || protocol == "webdav" && j.Total <= remote.WebDAVBlockSize))
}

// Relative includes the selected top-level folder, never the user's chosen
// destination base. Recheck each traversed parent on every resumed child.
func (j *transferJob) checkParents(ctx context.Context) error {
	local, server := j.Local, j.Directory
	for n := strings.Count(j.Relative, "/"); n > 0; n-- {
		if err := checkLocalFolder(local, nil); err != nil {
			return err
		}
		if err := remote.CheckFolder(ctx, j.session, server); err != nil {
			return err
		}
		local, server = filepath.Dir(local), path.Dir(server)
	}
	return nil
}

func checkLocalFolder(name string, expected os.FileInfo) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() || expected != nil && !os.SameFile(expected, info) {
		return fmt.Errorf("%s: %w", name, fileops.ErrSourceChanged)
	}
	return nil
}

// A folder occupies a worker for just one listing. Children use the same
// scheduler as individual files, including pause gates and checkpoints.
func (b *Browser) expandFolder(ctx context.Context, j *transferJob, progress func(int64)) ([]*transferJob, int, fileops.Result, error) {
	local, server := filepath.Join(j.Local, j.Name), path.Join(j.Directory, j.Name)
	var batch []*transferJob
	skipped := 0
	seen := map[string]bool{}
	add := func(entry remote.Entry, info os.FileInfo) error {
		progress(0)
		if err := ctx.Err(); err != nil {
			return err
		}
		if !transferName(entry.Name) || seen[entry.Name] || entry.Directory && entry.Regular {
			return fmt.Errorf("目录项 %q 无效或重复：%w", entry.Name, os.ErrInvalid)
		}
		seen[entry.Name] = true
		if !entry.Directory && !entry.Regular {
			skipped++
			return nil
		}
		child := &transferJob{transferInfo: transferInfo{
			ID: rand.Text(), Name: entry.Name, Folder: entry.Directory, Relative: path.Join(j.Relative, entry.Name),
			Directory: server, Local: local, Pane: j.Pane, Upload: j.Upload, Server: j.Server, Connection: j.Connection, State: "queued",
		}}
		if !entry.Directory {
			child.Total = entry.Size
		}
		if j.Upload {
			child.source = fileops.LocalItem{Path: filepath.Join(local, entry.Name), Info: info}
		}
		child.bind(j.session, j.protocol)
		batch = append(batch, child)
		return nil
	}
	dest := local
	prepare := func() error {
		if j.Upload {
			dest = server
			if err := checkLocalFolder(local, j.source.Info); err != nil {
				return err
			}
			if local == b.workspace.TransferDirectory() {
				return os.ErrPermission
			}
			entries, err := os.ReadDir(local)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if filepath.Join(local, e.Name()) == b.workspace.TransferDirectory() {
					skipped++
					continue
				}
				info, err := e.Info()
				if err != nil {
					return err
				}
				if err = add(remote.Entry{Name: e.Name(), Directory: info.IsDir(), Regular: info.Mode().IsRegular(), Size: info.Size()}, info); err != nil {
					return err
				}
			}
			return remote.EnsureFolder(ctx, j.session, server)
		}
		if err := remote.CheckFolder(ctx, j.session, server); err != nil {
			return err
		}
		view, err := j.session.List(ctx, server)
		if err != nil {
			return err
		}
		if view.Path != server {
			return fileops.ErrSourceChanged
		}
		for _, e := range view.Items {
			if err = add(e, nil); err != nil {
				return err
			}
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = os.Mkdir(local, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		return checkLocalFolder(local, nil)
	}
	if err := prepare(); err != nil {
		return nil, 0, fileops.Result{}, err
	}
	if err := b.persistBatch(ctx, batch, j.store.endpoint, filepath.Base(j.store.dir)); err != nil {
		return batch, 0, fileops.Result{}, err
	}
	progress(0)
	return batch, skipped, fileops.Result{Destination: dest}, nil
}
