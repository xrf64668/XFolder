package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"xfolder/internal/browser"
	"xfolder/internal/fileops"
)

type ArchiveCreateOptions struct {
	fileops.ZIPOptions
	Directory             string `json:"directory"`
	RecoverCreatedSources bool   `json:"recoverCreatedSources"`
}

type ArchiveResult struct {
	fileops.Result
	Recovered      int    `json:"recovered"`
	RecoveryError  string `json:"recoveryError,omitempty"`
	RecoveryNotice string `json:"recoveryNotice,omitempty"`
}

type ArchiveFolderTarget struct {
	Row    int    `json:"row"`
	Folder string `json:"folder"`
}

type ArchiveFolderFailure struct {
	Row   int    `json:"row"`
	Error string `json:"error"`
}

type ArchiveBatchResult struct {
	Cancelled int                    `json:"cancelled"`
	Completed int                    `json:"completed"`
	Skipped   int                    `json:"skipped,omitempty"`
	Failures  []ArchiveFolderFailure `json:"failures"`
}

func (b *Browser) ArchivePreferences() (browser.ArchivePreferences, error) {
	return b.workspace.ArchivePreferences()
}

func (b *Browser) SaveArchivePreferences(prefs browser.ArchivePreferences) error {
	if prefs.PasswordName != "" {
		name, err := normalizeArchivePasswordName(prefs.PasswordName)
		if err != nil {
			return err
		}
		catalog, err := b.ArchivePasswordCatalog()
		if err != nil {
			return err
		}
		if !slices.Contains(catalog.Names, name) {
			current, err := b.workspace.ArchivePreferences()
			if err != nil {
				return err
			}
			if (!catalog.Locked && catalog.Available) || current.PasswordName != name {
				return errArchivePasswordMissing
			}
		}
		prefs.PasswordName = name
	}
	return b.workspace.SaveArchivePreferences(prefs)
}

func (b *Browser) archiveSource(pane int, revision uint64, row int) (fileops.LocalItem, error) {
	path, info, err := b.workspace.SelectedPath(pane, revision, row)
	return fileops.LocalItem{Path: path, Info: info}, err
}

func (b *Browser) ListArchive(pane int, revision uint64, row int, password, preset string) ([]fileops.ArchiveItem, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return nil, err
	}
	defer finish()
	source, err := b.archiveSource(pane, revision, row)
	if err != nil {
		return nil, err
	}
	var items []fileops.ArchiveItem
	err = b.withArchivePassword(ctx, password, preset, func(candidate string) (bool, error) {
		items, err = fileops.ListProtectedArchive(ctx, source, candidate)
		return true, err
	})
	return items, err
}

func (b *Browser) PreviewArchive(pane int, revision uint64, row int, parts []string, limit int) ([]fileops.ArchiveItem, error) {
	if pane < 0 || pane >= len(b.archivePreviews) {
		return nil, errors.New("invalid archive preview pane")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	job := &searchJob{cancel: cancel}
	b.mu.Lock()
	if previous := b.archivePreviews[pane]; previous != nil {
		previous.cancel()
	}
	b.archivePreviews[pane] = job
	b.mu.Unlock()
	defer func() {
		cancel()
		b.mu.Lock()
		if b.archivePreviews[pane] == job {
			b.archivePreviews[pane] = nil
		}
		b.mu.Unlock()
	}()
	path, info, err := b.previewItemPath(pane, revision, row, parts)
	if err != nil {
		return nil, err
	}
	return fileops.PreviewArchive(ctx, fileops.LocalItem{Path: path, Info: info}, min(10000, max(1, limit)))
}

func archiveConflictDialog(name string, conflict fileops.ArchiveConflict) wailsruntime.MessageDialogOptions {
	action := "合并解压"
	question := fmt.Sprintf("解压「%s」时遇到同名文件夹，是否合并？", name)
	if conflict.Files > 0 {
		action = "覆盖解压"
		question = fmt.Sprintf("解压「%s」将覆盖 %d 个同名文件，是否继续？", name, conflict.Files)
	}
	message := question + "\n\n目标目录  " + conflict.Destination
	if conflict.Files > 0 {
		relative, err := filepath.Rel(conflict.Destination, conflict.FirstPath)
		if err != nil {
			relative = conflict.FirstPath
		}
		if conflict.Files > 1 {
			relative += fmt.Sprintf(" 等 %d 项", conflict.Files)
		}
		message += "\n同名文件  " + relative
	}
	message += "\n\n其他文件会保留。"
	options := wailsruntime.MessageDialogOptions{
		Type: wailsruntime.QuestionDialog, Title: "确认解压", Message: message,
		Buttons: []string{"取消", action}, DefaultButton: "取消", CancelButton: "取消",
	}
	// Wails uses the system Yes/No buttons outside macOS.
	if runtime.GOOS != "darwin" {
		options.DefaultButton, options.CancelButton = "No", "No"
		if runtime.GOOS == "linux" {
			// GTK receives the Wails message as a format string.
			options.Message = strings.ReplaceAll(message, "%", "%%")
		}
	}
	return options
}

func (b *Browser) archiveDestination(source fileops.LocalItem, folder *string, directory string) fileops.ArchiveDestination {
	dest := fileops.ArchiveDestination{Directory: directory, Folder: folder}
	if b.ctx != nil {
		dest.Confirm = func(conflict fileops.ArchiveConflict) (bool, error) {
			options := archiveConflictDialog(filepath.Base(source.Path), conflict)
			answer, err := wailsruntime.MessageDialog(b.ctx, options)
			return answer == options.Buttons[1] || answer == "Yes", err
		}
	}
	return dest
}

func (b *Browser) ExtractArchive(pane int, revision uint64, row int, name string, items []string, password, preset string, recoverSource bool) (ArchiveResult, error) {
	var result ArchiveResult
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return result, err
	}
	defer finish()
	source, err := b.archiveSource(pane, revision, row)
	if err != nil {
		return result, err
	}
	var extracted fileops.ArchiveExtraction
	err = b.withArchivePassword(ctx, password, preset, func(candidate string) (bool, error) {
		extracted, err = fileops.ExtractArchiveTo(ctx, source, b.archiveDestination(source, &name, ""), items, candidate)
		return extracted.StagePath == "", err
	})
	if err == fileops.ErrArchiveDeclined {
		return ArchiveResult{}, nil
	}
	result.Result = extracted.Result
	if err != nil || !recoverSource || len(items) != 0 {
		return result, err
	}
	if result.Skipped > 0 {
		result.RecoveryNotice = "已保留原压缩包"
		return result, nil
	}
	split, checkErr := archiveHasVolumeSiblings(source.Path)
	if checkErr != nil {
		result.RecoveryError = checkErr.Error()
	} else if extracted.Split || split {
		result.RecoveryNotice = "已保留分卷归档"
	} else {
		b.recoverArchiveSources(ctx, pane, revision, []int{row}, &result)
	}
	return result, nil
}

func (b *Browser) ExtractArchiveHere(pane int, revision uint64, row int, parts []string) (fileops.Result, error) {
	return b.extractArchiveDirect(pane, revision, row, parts, nil, false)
}

func (b *Browser) ExtractArchiveToFolder(pane int, revision uint64, row int, parts []string, folder string) (fileops.Result, error) {
	return b.extractArchiveDirect(pane, revision, row, parts, &folder, false)
}

func (b *Browser) ExtractArchiveToChosenDirectory(pane int, revision uint64, row int, parts []string) (fileops.Result, error) {
	return b.extractArchiveDirect(pane, revision, row, parts, nil, true)
}

func (b *Browser) ExtractArchivesToFolders(pane int, revision uint64, targets []ArchiveFolderTarget) (ArchiveBatchResult, error) {
	var result ArchiveBatchResult
	if len(targets) == 0 {
		return result, errors.New("请选择压缩包")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return result, err
	}
	defer finish()
	if _, err := b.workspace.PanePath(pane, revision); err != nil {
		return result, err
	}

	type archiveJob struct {
		source fileops.LocalItem
		err    error
	}
	jobs := make([]archiveJob, len(targets))
	for i, target := range targets {
		if ctx.Err() != nil {
			return result, nil
		}
		jobs[i].source, jobs[i].err = b.archiveSource(pane, revision, target.Row)
	}
	for i, target := range targets {
		if ctx.Err() != nil {
			break
		}
		job := jobs[i]
		if job.err == nil {
			var extracted fileops.Result
			extracted, job.err = b.extractArchiveSourceDirect(ctx, job.source, &target.Folder, "")
			if job.err == nil && extracted.Destination == "" {
				result.Cancelled++
				continue
			}
			if job.err == nil {
				result.Skipped += extracted.Skipped
			}
		}
		if job.err != nil {
			result.Failures = append(result.Failures, ArchiveFolderFailure{Row: target.Row, Error: job.err.Error()})
		} else {
			result.Completed++
		}
	}
	return result, nil
}

func (b *Browser) extractArchiveDirect(pane int, revision uint64, row int, parts []string, folder *string, chooseDirectory bool) (fileops.Result, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return fileops.Result{}, err
	}
	defer finish()
	path, info, err := b.previewItemPath(pane, revision, row, parts)
	if err != nil {
		return fileops.Result{}, err
	}
	var directory string
	if chooseDirectory {
		if !info.Mode().IsRegular() {
			return fileops.Result{}, errors.New("请选择压缩包")
		}
		directory, err = wailsruntime.OpenDirectoryDialog(b.ctx, wailsruntime.OpenDialogOptions{
			Title: "选择解压目录", DefaultDirectory: filepath.Dir(path), CanCreateDirectories: true,
		})
		if err != nil || directory == "" {
			return fileops.Result{}, err
		}
	}
	return b.extractArchiveSourceDirect(ctx, fileops.LocalItem{Path: path, Info: info}, folder, directory)
}

func (b *Browser) extractArchiveSourceDirect(ctx context.Context, source fileops.LocalItem, folder *string, directory string) (fileops.Result, error) {
	if !source.Info.Mode().IsRegular() {
		return fileops.Result{}, errors.New("请选择压缩包")
	}
	var result fileops.Result
	err := b.withArchivePassword(ctx, "", "", func(password string) (bool, error) {
		extracted, err := fileops.ExtractArchiveTo(ctx, source, b.archiveDestination(source, folder, directory), nil, password)
		result = extracted.Result
		return result.StagePath == "", err
	})
	if err == fileops.ErrArchiveDeclined {
		return fileops.Result{}, nil
	}
	if errors.Is(err, fileops.ErrArchivePassword) {
		err = errors.New("压缩包需要密码，请通过「解压…」输入密码")
	} else if errors.Is(err, os.ErrExist) {
		err = fmt.Errorf("目标目录已有同名项目：%w", err)
	}
	return result, err
}

func (b *Browser) CreateArchive(pane int, revision uint64, rows []int, name string, options ArchiveCreateOptions, preset string) (ArchiveResult, error) {
	var result ArchiveResult
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return result, err
	}
	defer finish()
	directory, err := b.workspace.PanePath(pane, revision)
	if err != nil {
		return result, err
	}
	sources := make([]fileops.LocalItem, 0, len(rows))
	seen := make(map[int]bool, len(rows))
	for _, row := range rows {
		if seen[row] {
			return result, fileops.ErrSourceChanged
		}
		seen[row] = true
		source, err := b.archiveSource(pane, revision, row)
		if err != nil {
			return result, err
		}
		sources = append(sources, source)
	}
	if options.Directory != "" {
		directory, err = archiveDestination(options.Directory, sources)
		if err != nil {
			return result, err
		}
	}
	extension := strings.ToLower(filepath.Ext(name))
	if extension != ".zip" && extension != ".7z" {
		return result, errors.New("archive name must end in .zip or .7z")
	}
	options.Password, err = resolveArchivePassword(options.Password, preset)
	if err != nil {
		return result, err
	}
	create := fileops.CreateZIP
	if extension == ".7z" || options.Password != "" || options.VolumeMiB > 0 {
		create = fileops.CreateSevenZip
	}
	result.Result, err = create(ctx, directory, name, sources, options.ZIPOptions)
	if err != nil || !options.RecoverCreatedSources {
		return result, err
	}
	b.recoverArchiveSources(ctx, pane, revision, rows, &result)
	return result, nil
}

func (b *Browser) recoverArchiveSources(ctx context.Context, pane int, revision uint64, rows []int, result *ArchiveResult) {
	retained := b.workspace.Operate(ctx, browser.Operation{
		Action: fileops.Remove, Pane: pane, SourceRevision: revision, Rows: rows,
	})
	result.Recovered, result.RecoveryError = retained.Completed, retained.Error
	if result.RecoveryError != "" && len(retained.Recoveries) != 0 {
		result.RecoveryError += " (" + strings.Join(retained.Recoveries, ", ") + ")"
	}
}

func archiveHasVolumeSiblings(source string) (bool, error) {
	name := strings.ToLower(filepath.Base(source))
	ext := filepath.Ext(name)
	if ext == ".001" {
		return true, nil
	}
	if ext != ".zip" && ext != ".rar" {
		return false, nil
	}
	stem := strings.TrimSuffix(name, ext)
	if ext == ".rar" {
		if part, ok := strings.CutPrefix(filepath.Ext(stem), ".part"); ok && part != "" {
			if _, err := strconv.ParseUint(part, 10, 64); err == nil {
				return true, nil
			}
		}
	}
	entries, err := os.ReadDir(filepath.Dir(source))
	if err != nil {
		return false, err
	}
	prefix := stem + "." + ext[1:2]
	for _, entry := range entries {
		if suffix, ok := strings.CutPrefix(strings.ToLower(entry.Name()), prefix); ok &&
			len(suffix) == 2 && suffix[0] >= '0' && suffix[0] <= '9' && suffix[1] >= '0' && suffix[1] <= '9' {
			return true, nil
		}
	}
	return false, nil
}

func archiveDestination(directory string, sources []fileops.LocalItem) (string, error) {
	if !filepath.IsAbs(directory) {
		return "", errors.New("archive destination must be an absolute directory")
	}
	directory, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(directory)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("archive destination must be a directory")
	}
	// Staging inside a selected folder would make the archive include its own output.
	for current := directory; ; current = filepath.Dir(current) {
		for _, source := range sources {
			if source.Info.IsDir() && os.SameFile(source.Info, info) {
				return "", errors.New("archive destination cannot be inside a selected folder")
			}
		}
		parent := filepath.Dir(current)
		if parent == current {
			return directory, nil
		}
		info, err = os.Stat(parent)
		if err != nil {
			return "", err
		}
	}
}
