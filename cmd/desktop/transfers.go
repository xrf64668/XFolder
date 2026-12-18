package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"xfolder/internal/fileops"
	"xfolder/internal/remote"
)

const maxParallelTransfers = 3

type transferRequest struct {
	Connection string         `json:"connection"`
	Directory  string         `json:"directory"`
	Pane       int            `json:"pane"`
	Revision   uint64         `json:"revision"`
	Move       bool           `json:"move"`
	Rows       []int          `json:"rows"`
	Files      []remote.Entry `json:"files"`
}

type transferInfo struct {
	ID          string `json:"id"`
	Connection  string `json:"connection"`
	Server      string `json:"server"`
	Directory   string `json:"directory"`
	Pane        int    `json:"pane"`
	Local       string `json:"local"`
	Name        string `json:"name"`
	Folder      bool   `json:"folder,omitempty"`
	Relative    string `json:"relative,omitempty"`
	Skipped     int    `json:"skipped,omitempty"`
	Upload      bool   `json:"upload"`
	Move        bool   `json:"move"`
	State       string `json:"state"`
	Bytes       int64  `json:"bytes"`
	Total       int64  `json:"total"`
	Speed       int64  `json:"speed"`
	Destination string `json:"destination"`
	Recovery    string `json:"recovery"`
	Restart     bool   `json:"restart"`
	Error       string `json:"error"`
}

// Browser.mu protects the queue and snapshots. Never hold it across I/O or a
// pause. Each worker owns its source, destination and session until it exits.
type transferJob struct {
	transferInfo
	session   remote.FileSession
	protocol  string
	source    fileops.LocalItem
	store     *transferStore
	broken    string
	cancel    context.CancelCauseFunc
	gate      chan struct{}
	sampled   time.Time
	lastBytes int64
	done      chan struct{}
	err       error
}

func (j *transferJob) finished() bool {
	return j.State == "done" || j.State == "failed" || j.State == "cancelled"
}

func (b *Browser) hasTransfersLocked(connection string) bool {
	return slices.ContainsFunc(b.transfers, func(j *transferJob) bool {
		return j.Connection != "" && !j.finished() && (connection == "" || j.Connection == connection)
	})
}

func (b *Browser) ServerTransfers() []transferInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]transferInfo, 0, len(b.transfers))
	now := time.Now()
	for _, j := range b.transfers {
		if elapsed := now.Sub(j.sampled); j.State == "running" && elapsed >= 300*time.Millisecond {
			j.Speed = int64(float64(max(0, j.Bytes-j.lastBytes)) / elapsed.Seconds())
			j.sampled, j.lastBytes = now, j.Bytes
		}
		out = append(out, j.transferInfo)
	}
	return out
}

func (b *Browser) StartServerTransfers(req transferRequest) error {
	if req.Connection == "" {
		return errors.New("请选择服务器")
	}
	return b.enqueueTransfers(req, nil)
}

func (b *Browser) enqueueTransfers(req transferRequest, single *transferJob) error {
	if !path.IsAbs(req.Directory) || strings.ContainsRune(req.Directory, 0) || (len(req.Rows) == 0) == (len(req.Files) == 0) {
		return errors.New("请选择要传输的文件和目录")
	}
	local, err := b.workspace.PanePath(req.Pane, req.Revision)
	if err != nil {
		return err
	}
	var batch []*transferJob
	seen := make(map[string]bool)
	add := func(name string, folder bool, size int64, source fileops.LocalItem) error {
		if !transferName(name) || seen[name] {
			return errors.New("文件名无效或重复")
		}
		if folder && (single != nil || req.Move) {
			return errors.New("文件夹仅支持复制，请取消勾选「传输成功后，将原件保留到恢复区」")
		}
		seen[name] = true
		j := single
		if j == nil {
			j = &transferJob{}
		}
		if j.ID == "" {
			j.ID = rand.Text()
		}
		j.Name, j.Total, j.source = name, size, source
		if folder {
			j.Folder, j.Relative, j.Total = true, name, 0
		}
		j.Upload, j.Move, j.State = source.Info != nil, req.Move, "queued"
		j.Directory, j.Local, j.Pane = req.Directory, local, req.Pane
		batch = append(batch, j)
		return nil
	}
	for _, row := range req.Rows {
		source, info, err := b.workspace.SelectedPath(req.Pane, req.Revision, row)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return errors.New("只能上传普通文件或文件夹")
		}
		if err := add(filepath.Base(source), info.IsDir(), info.Size(), fileops.LocalItem{Path: source, Info: info}); err != nil {
			return err
		}
	}
	for _, file := range req.Files {
		if file.Regular == file.Directory {
			return errors.New("只能下载普通文件或文件夹")
		}
		if err := add(file.Name, file.Directory, file.Size, fileops.LocalItem{}); err != nil {
			return err
		}
	}
	// Serialize acceptance with the final check and swap in SaveAndReconnectServer.
	b.settingsMu.Lock()
	defer b.settingsMu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	conn := b.remote
	if conn == nil || (req.Connection != "" && (conn.id != req.Connection || conn.path != req.Directory)) {
		return errors.New("服务器或目标目录已变更，请重新选择")
	}
	if b.closingTransfers || b.installing || b.restartUpdate != nil {
		return errors.New("正在安装更新")
	}
	if req.Move && len(req.Files) > 0 && !remote.CanMove(conn.session) {
		return errors.New("此服务器不支持将原件移至恢复区")
	}
	for _, j := range batch {
		j.Connection, j.Server = conn.id, conn.profile.Name
		j.bind(conn.session, conn.profile.Protocol)
	}
	if single == nil {
		if err := b.persistBatch(context.Background(), batch, transferEndpoint(conn.profile), ""); err != nil {
			for _, j := range batch {
				j.release(true)
			}
			return fmt.Errorf("保存传输任务失败：%w", err)
		}
	}
	b.transfers = append(b.transfers, batch...)
	b.scheduleTransfersLocked()
	return nil
}

func (b *Browser) scheduleTransfersLocked() {
	if b.closingTransfers {
		return
	}
	slots := maxParallelTransfers
	for _, j := range b.transfers {
		if j.cancel != nil && j.gate == nil {
			slots--
		}
	}
	for _, j := range b.transfers {
		if slots <= 0 {
			break
		}
		if j.State != "queued" {
			continue
		}
		slots--
		j.State, j.sampled, j.lastBytes = "running", time.Now(), j.Bytes
		j.Error = ""
		if j.gate != nil {
			close(j.gate)
			j.gate = nil
			continue
		}
		ctx, cancel := context.WithCancelCause(context.Background())
		j.cancel = cancel
		b.transferWorkers.Add(1)
		go b.runTransfer(ctx, j)
	}
}

func (b *Browser) runTransfer(ctx context.Context, j *transferJob) {
	defer b.transferWorkers.Done()
	firstSample := true
	progress := func(n, total int64) {
		b.mu.Lock()
		// Measure only new bytes after the provider confirms the offset.
		if (firstSample && (total >= 0 || j.Upload)) || n < j.Bytes {
			firstSample = false
			j.lastBytes = n
		}
		j.Bytes = n
		if total >= 0 {
			j.Total = total
		}
		for j.State == "paused" || j.State == "queued" {
			gate := make(chan struct{})
			j.gate = gate
			b.scheduleTransfersLocked()
			b.mu.Unlock()
			select {
			case <-gate:
			case <-ctx.Done():
				return
			}
			b.mu.Lock()
		}
		b.mu.Unlock()
	}
	ctx = remote.WithTransferProgress(ctx, progress)
	if j.store != nil {
		ctx = remote.WithCheckpoint(ctx, j.store.dir)
	}
	progress(j.Bytes, -1)
	firstSample = true
	var result fileops.Result
	var children []*transferJob
	var skipped int
	report := func(n int64) { progress(n, -1) }
	err := j.checkParents(ctx)
	if err == nil {
		if j.Folder {
			children, skipped, result, err = b.expandFolder(ctx, j, report)
		} else {
			result, err = b.copyTransfer(ctx, j, report)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if j.Folder {
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			// Commit the handoff only once every child has a durable record.
			err = os.Remove(filepath.Join(j.store.dir, "task.json"))
		}
		if err == nil {
			j.Skipped = skipped
			b.transfers = append(b.transfers, children...)
		} else {
			result = fileops.Result{}
			for _, child := range children {
				child.release(true)
			}
		}
	}
	if j.store != nil && j.State != "cancelling" && canRetryTransfer(result, err) {
		if j.Upload && remote.WebDAVRequiresRestart(j.store.dir) {
			j.Restart = true
		}
		j.cancel(context.Canceled)
		if remote.ConnectionLost(err) {
			j.broken = j.Connection
		}
		j.cancel, j.gate, j.session = nil, nil, nil
		j.Connection, j.Speed, j.Error = "", 0, err.Error()
		if j.State != "paused" {
			j.State = "waiting"
		}
		_ = j.save()
		if b.closingTransfers {
			j.release(false)
		}
		b.scheduleTransfersLocked()
		return
	}
	j.Destination, j.Recovery = result.Destination, result.RecoveryPath
	j.finish(err)
	b.scheduleTransfersLocked()
}

// A failure retaining the original after publication must not replay the copy.
func canRetryTransfer(result fileops.Result, err error) bool {
	return err != nil && result.Destination == "" && result.RecoveryPath == "" &&
		!errors.Is(err, os.ErrInvalid) && !errors.Is(err, fileops.ErrSourceChanged) && !errors.Is(err, os.ErrExist) &&
		!errors.Is(err, os.ErrPermission) && !errors.Is(err, os.ErrNotExist)
}

func (b *Browser) copyTransfer(ctx context.Context, j *transferJob, progress func(int64)) (fileops.Result, error) {
	if err := ctx.Err(); err != nil {
		return fileops.Result{}, err
	}
	remotePath := path.Join(j.Directory, j.Name)
	if !j.Upload {
		result, err := remote.DownloadFile(ctx, j.session, remotePath, j.Local, filepath.Join(b.workspace.StateDirectory(), "server-downloads"))
		if err == nil && j.Move {
			result.RecoveryPath, err = remote.RetainRemoteFile(ctx, j.session, remotePath)
		}
		return result, err
	}
	source, err := j.localSource()
	if err != nil {
		return fileops.Result{}, err
	}
	location, err := remote.UploadFileWithProgress(ctx, j.session, source, remotePath, progress)
	result := fileops.Result{Destination: location}
	if err != nil || !j.Move {
		return result, err
	}
	stored, err := fileops.Run(ctx, fileops.Request{Action: fileops.Remove, SourceDir: filepath.Dir(source.Path), Name: j.Name, SourceInfo: source.Info})
	result.RecoveryPath = stored.RecoveryPath
	if stored.RecoveryPath != "" {
		err = errors.Join(err, b.workspace.RecordRecoveries([]string{stored.RecoveryPath}))
	}
	if err != nil {
		return result, fmt.Errorf("已复制至 %s，本地原件处理失败：%w", location, err)
	}
	return result, nil
}

func (j *transferJob) finish(err error) {
	j.release(true)
	switch {
	case err == nil:
		j.State, j.Total = "done", j.Bytes
	case j.State == "cancelling" || errors.Is(err, context.Canceled):
		j.State = "cancelled"
	default:
		j.State = "failed"
	}
	if err != nil {
		j.Error = err.Error()
	}
	if j.cancel != nil {
		j.cancel(context.Canceled)
	}
	j.Speed, j.cancel, j.gate, j.session, j.source = 0, nil, nil, nil, fileops.LocalItem{}
	if j.done != nil {
		j.err = err
		close(j.done)
	}
}

func (j *transferJob) stop() {
	if j.cancel == nil {
		j.finish(context.Canceled)
	} else {
		j.State, j.Speed = "cancelling", 0
		if j.store != nil {
			record := filepath.Join(j.store.dir, "task.json")
			if j.Folder {
				_ = os.Rename(record, filepath.Join(j.store.dir, "cancelled"))
			} else {
				_ = os.Remove(record)
			}
		}
		j.cancel(context.Canceled)
	}
}

func (b *Browser) cancelTransfersLocked(connection string) {
	for _, j := range b.transfers {
		if !j.finished() && (connection == "" || j.Connection == connection) {
			j.stop()
		}
	}
}

func (b *Browser) ControlServerTransfer(id, action string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if action == "clear" {
		b.transfers = slices.DeleteFunc(b.transfers, (*transferJob).finished)
		return nil
	}
	for _, j := range b.transfers {
		if j.ID != id || j.finished() {
			continue
		}
		if action == "resume" && j.session == nil && j.store != nil && !b.closingTransfers {
			j.State = "waiting"
			for _, conn := range b.connections {
				if conn.id != j.broken && transferEndpoint(conn.profile) == j.store.endpoint {
					b.attachTransfersLocked(conn)
					return j.save()
				}
			}
			_ = j.save()
			return errors.New("请重新连接原服务器")
		}
		switch {
		case action == "pause" && (j.State == "queued" || j.State == "running"):
			j.State, j.Speed = "paused", 0
		case action == "resume" && j.State == "paused":
			// A pause requested between chunks may not have reached the gate yet.
			if j.cancel != nil && j.gate == nil {
				j.State, j.sampled, j.lastBytes = "running", time.Now(), j.Bytes
				j.Error = ""
			} else {
				j.State = "queued"
			}
		case action == "cancel":
			j.stop()
		default:
			return errors.New("任务状态已改变")
		}
		b.scheduleTransfersLocked()
		if action != "cancel" {
			return j.save()
		}
		return nil
	}
	return errors.New("传输任务已结束")
}

// Keep the single-file desktop API on the same scheduler.
func (b *Browser) UploadServerFile(id, connection, directory string, pane int, revision uint64, row int, move bool) (string, error) {
	j := &transferJob{done: make(chan struct{})}
	j.ID = id
	err := b.enqueueTransfers(transferRequest{Connection: connection, Directory: directory, Pane: pane, Revision: revision, Rows: []int{row}, Move: move}, j)
	if err != nil {
		return "", err
	}
	<-j.done
	return j.Destination, j.err
}

func (b *Browser) CancelServerUpload(id string) bool {
	return b.ControlServerTransfer(id, "cancel") == nil
}
