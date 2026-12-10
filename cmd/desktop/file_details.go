package main

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"hash"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"xfolder/internal/browser"
	"xfolder/internal/fileops"
)

func (b *Browser) PaneSpace(pane int, revision uint64) (uint64, error) {
	path, err := b.workspace.PanePath(pane, revision)
	if err != nil {
		return 0, err
	}
	return availableBytes(path)
}

func (b *Browser) FolderSizes(pane int, revision uint64, rows []int) (int64, error) {
	if pane < 0 || pane >= len(b.sizes) {
		return 0, errors.New("unknown pane")
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &searchJob{cancel: cancel}
	b.mu.Lock()
	if previous := b.sizes[pane]; previous != nil {
		previous.cancel()
	}
	b.sizes[pane] = job
	b.mu.Unlock()
	defer func() {
		cancel()
		b.mu.Lock()
		if b.sizes[pane] == job {
			b.sizes[pane] = nil
		}
		b.mu.Unlock()
	}()
	var size int64
	for _, row := range rows {
		path, expected, err := b.workspace.SelectedPath(pane, revision, row)
		if err != nil {
			return 0, err
		}
		if !expected.IsDir() {
			continue
		}
		err = filepath.WalkDir(path, func(current string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if current == path {
				info, err := entry.Info()
				if err != nil {
					return err
				}
				if !os.SameFile(expected, info) {
					return fileops.ErrSourceChanged
				}
			} else if entry.Type().IsRegular() {
				info, err := entry.Info()
				if err != nil {
					return err
				}
				size += info.Size()
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	return size, nil
}

func (b *Browser) CancelFolderSizes(pane int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if pane >= 0 && pane < len(b.sizes) && b.sizes[pane] != nil {
		b.sizes[pane].cancel()
	}
}

type textPreview struct {
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
	Supported bool   `json:"supported"`
}

const textPreviewLimit = 32 << 10

func (b *Browser) PreviewText(pane int, revision uint64, row int) (textPreview, error) {
	path, info, err := b.workspace.SelectedPath(pane, revision, row)
	if err != nil || !info.Mode().IsRegular() {
		return textPreview{}, err
	}
	file, err := openRegular(path, info)
	if err != nil {
		return textPreview{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, textPreviewLimit+1))
	if err != nil {
		return textPreview{}, err
	}
	return makeTextPreview(data), nil
}

func makeTextPreview(data []byte) textPreview {
	return makeBoundedTextPreview(data, textPreviewLimit)
}

func makeBoundedTextPreview(data []byte, limit int) textPreview {
	truncated := len(data) > limit
	if truncated {
		data = data[:limit]
		for len(data) > limit-4 && !utf8.Valid(data) {
			data = data[:len(data)-1]
		}
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return textPreview{}
	}
	return textPreview{Text: string(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})), Truncated: truncated, Supported: true}
}

func openRegular(path string, expected fs.FileInfo) (*os.File, error) {
	if !expected.Mode().IsRegular() {
		return nil, errors.New("select a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && os.SameFile(expected, info) && info.Mode().IsRegular() {
		return file, nil
	}
	file.Close()
	if err != nil {
		return nil, err
	}
	return nil, fileops.ErrSourceChanged
}

type fileDigest struct {
	Algorithm string `json:"algorithm"`
	Value     string `json:"value"`
}

type fileHashes struct {
	Path    string       `json:"path"`
	Digests []fileDigest `json:"digests"`
}

func (b *Browser) HashFiles(pane int, revision uint64, rows []int, comparison string) ([]fileHashes, error) {
	if len(rows) < 1 || len(rows) > 2 || comparison != "" && len(rows) != 1 {
		return nil, errors.New("select one or two regular files")
	}
	results := make([]fileHashes, 0, 2)
	for _, row := range rows {
		path, info, err := b.workspace.SelectedPath(pane, revision, row)
		if err != nil {
			return nil, err
		}
		result, err := digestFile(path, info)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	if comparison != "" {
		if !filepath.IsAbs(comparison) {
			return nil, errors.New("comparison file must have an absolute path")
		}
		info, err := os.Lstat(comparison)
		if err != nil {
			return nil, err
		}
		result, err := digestFile(comparison, info)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, nil
}

func digestFile(path string, info fs.FileInfo) (fileHashes, error) {
	file, err := openRegular(path, info)
	if err != nil {
		return fileHashes{}, err
	}
	defer file.Close()
	names := []string{"MD5", "SHA-1", "SHA-224", "SHA-256", "SHA-384", "SHA-512", "CRC32"}
	algorithms := []hash.Hash{md5.New(), sha1.New(), sha256.New224(), sha256.New(), sha512.New384(), sha512.New(), crc32.NewIEEE()}
	writers := make([]io.Writer, len(algorithms))
	for i, algorithm := range algorithms {
		writers[i] = algorithm
	}
	written, err := io.Copy(io.MultiWriter(writers...), file)
	if err != nil {
		return fileHashes{}, err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return fileHashes{}, err
	}
	if !os.SameFile(info, current) || written != info.Size() || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return fileHashes{}, fileops.ErrSourceChanged
	}
	result := fileHashes{Path: path, Digests: make([]fileDigest, len(algorithms))}
	for i, algorithm := range algorithms {
		result.Digests[i] = fileDigest{Algorithm: names[i], Value: hex.EncodeToString(algorithm.Sum(nil))}
	}
	return result, nil
}

type folderSyncJob struct {
	plan                        fileops.SyncPlan
	left, right                 int
	leftRevision, rightRevision uint64
}

func (b *Browser) ApplyFolderSync(choices []fileops.SyncChoice) (fileops.SyncResult, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return fileops.SyncResult{}, err
	}
	defer finish()
	b.mu.Lock()
	job := b.syncPlan
	b.syncPlan = nil
	b.mu.Unlock()
	if job == nil {
		return fileops.SyncResult{}, errors.New("compare directories before applying changes")
	}
	if job.left >= 0 {
		if _, err := b.workspace.PanePath(job.left, job.leftRevision); err != nil {
			return fileops.SyncResult{}, err
		}
		if _, err := b.workspace.PanePath(job.right, job.rightRevision); err != nil {
			return fileops.SyncResult{}, err
		}
	}
	result := job.plan.Run(ctx, choices)
	if err := b.workspace.RecordRecoveries(result.Recoveries); err != nil {
		result.Error = strings.TrimSpace(result.Error + "\nCould not record recovery paths: " + err.Error())
	}
	return result, nil
}

func (b *Browser) CompareFolders(left int, leftRevision uint64, right int, rightRevision uint64, filter fileops.FolderFilter) ([]fileops.FolderDifference, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return nil, err
	}
	defer finish()
	b.mu.Lock()
	b.syncPlan = nil
	b.mu.Unlock()
	a, err := b.workspace.PanePath(left, leftRevision)
	if err != nil {
		return nil, err
	}
	c, err := b.workspace.PanePath(right, rightRevision)
	if err != nil {
		return nil, err
	}
	return b.compareForSync(ctx, a, c, filter, folderSyncJob{left: left, right: right, leftRevision: leftRevision, rightRevision: rightRevision})
}

func (b *Browser) CompareSyncPreset(left, right string, filter fileops.FolderFilter) ([]fileops.FolderDifference, error) {
	if !filepath.IsAbs(left) || !filepath.IsAbs(right) {
		return nil, errors.New("sync folders must use absolute paths")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return nil, err
	}
	defer finish()
	return b.compareForSync(ctx, left, right, filter, folderSyncJob{left: -1})
}

func (b *Browser) compareForSync(ctx context.Context, left, right string, filter fileops.FolderFilter, job folderSyncJob) ([]fileops.FolderDifference, error) {
	b.mu.Lock()
	b.syncPlan = nil
	b.mu.Unlock()
	plan, err := fileops.PlanSync(ctx, left, right, filter)
	if err != nil {
		return nil, err
	}
	job.plan = plan
	b.mu.Lock()
	b.syncPlan = &job
	b.mu.Unlock()
	return plan.Items, nil
}

func (b *Browser) SyncPresets(action string, preset browser.SyncPreset) ([]browser.SyncPreset, error) {
	return b.workspace.SyncPresets(action, preset)
}

func (b *Browser) PlanRename(pane int, revision uint64, rows []int, rule browser.RenameRule, names []string) (browser.RenamePlan, error) {
	return b.workspace.PlanRename(pane, revision, rows, rule, names)
}

func (b *Browser) ApplyRename(pane int, revision uint64, rows []int, names []string) (browser.RenameResult, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return browser.RenameResult{}, err
	}
	defer finish()
	return b.workspace.ApplyRename(ctx, pane, revision, rows, names)
}

func (b *Browser) RenameHistory() ([]browser.RenameLog, error) {
	return b.workspace.RenameHistory()
}

func (b *Browser) RenamePresets(action string, rule browser.RenameRule) ([]browser.RenameRule, error) {
	return b.workspace.RenamePresets(action, rule)
}
