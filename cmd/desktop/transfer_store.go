package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"xfolder/internal/fileops"
	"xfolder/internal/remote"
)

// Keep the endpoint binding, not a profile, password or credential reference.
// A profile rename is harmless. A new account, host key or rclone config isn't.
func transferEndpoint(p remote.Profile) string {
	if p.Protocol == "" {
		p.Protocol = "sftp"
	}
	identity := []string{p.Protocol, p.Host, fmt.Sprint(p.Port), p.User, p.Fingerprint}
	if p.Protocol == "rclone" {
		identity = append(identity, p.KeyFile, p.Program)
	}
	data, _ := json.Marshal(identity)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

type storedTransfer struct {
	Task     transferInfo
	Endpoint string
	Modified time.Time
	Parent   string `json:",omitempty"`
}

type transferStore struct {
	dir      string
	lock     *os.File
	endpoint string
	parent   string
	modified time.Time
}

func claimTransfer(dir string) (*transferStore, error) {
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockTransfer(f); err != nil {
		f.Close()
		return nil, err
	}
	return &transferStore{dir: dir, lock: f}, nil
}

func (j *transferJob) save() error {
	if j.store == nil {
		return nil
	}
	info := j.transferInfo
	info.Connection, info.Error, info.Speed = "", "", 0
	data, err := json.Marshal(storedTransfer{info, j.store.endpoint, j.store.modified, j.store.parent})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(j.store.dir, ".record-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(j.store.dir, "task.json"))
}

func (j *transferJob) release(discard bool) {
	if j.store == nil {
		return
	}
	dir := j.store.dir
	if discard {
		_ = os.Remove(filepath.Join(dir, "task.json"))
	}
	j.store.lock.Close()
	j.store = nil
	if discard {
		// Only remove files in the private per-task directory we created.
		_ = os.RemoveAll(dir)
	}
}

func (b *Browser) persistBatch(ctx context.Context, batch []*transferJob, endpoint, parent string) error {
	root := b.workspace.TransferDirectory()
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	for _, j := range batch {
		if err := ctx.Err(); err != nil {
			return err
		}
		dir := filepath.Join(root, rand.Text())
		if err := os.Mkdir(dir, 0700); err != nil {
			return err
		}
		store, err := claimTransfer(dir)
		if err != nil {
			return err
		}
		j.store = store
		store.endpoint, store.parent = endpoint, parent
		if j.Upload {
			store.modified = j.source.Info.ModTime()
		}
		if err = j.save(); err != nil {
			return err
		}
	}
	return nil
}

func pendingHandoff(root, parent string) bool {
	if !transferToken.MatchString(parent) {
		return false
	}
	for _, marker := range []string{"task.json", "cancelled"} {
		if _, err := os.Stat(filepath.Join(root, parent, marker)); err == nil {
			return true
		}
	}
	return false
}

var transferToken = regexp.MustCompile("^[A-Z2-7]{26}$")

// The main window reclaims abandoned jobs from any window. The OS releases
// the claim on process exit, including after a crash.
func (b *Browser) restoreTransfers() {
	root := b.workspace.TransferDirectory()
	dirs, _ := os.ReadDir(root)
	for _, d := range dirs {
		if !d.IsDir() || !transferToken.MatchString(d.Name()) {
			continue
		}
		store, err := claimTransfer(filepath.Join(root, d.Name()))
		if err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(store.dir, "task.json"))
		var rec storedTransfer
		if err != nil || json.Unmarshal(data, &rec) != nil {
			store.lock.Close()
			continue
		}
		// A crash before the folder handed off its complete batch can leave
		// provisional children. Only the original folder may be replayed.
		if pendingHandoff(root, rec.Parent) {
			(&transferJob{store: store}).release(true)
			continue
		}
		t := rec.Task
		if !transferToken.MatchString(t.ID) || len(rec.Endpoint) != 64 || !path.IsAbs(t.Directory) || !filepath.IsAbs(t.Local) || !transferName(t.Name) ||
			(t.Folder && (t.Move || t.Relative == "")) || (t.Relative != "" && (path.Base(t.Relative) != t.Name || path.Clean(t.Relative) != t.Relative || path.IsAbs(t.Relative) || strings.HasPrefix(t.Relative, "../"))) {
			store.lock.Close()
			continue
		}
		store.endpoint, store.modified = rec.Endpoint, rec.Modified
		t.Connection, t.Speed = "", 0
		if t.State != "paused" {
			t.State = "waiting"
		}
		if t.Upload {
			t.Restart = t.Restart || remote.WebDAVRequiresRestart(store.dir)
		} else {
			if f, err := os.Lstat(filepath.Join(store.dir, "download.part")); err == nil && f.Mode().IsRegular() {
				t.Bytes = f.Size()
			}
		}
		b.transfers = append(b.transfers, &transferJob{transferInfo: t, store: store})
	}
}

// Called only after a verified connection, including user-configured startup.
// Jobs paused by hand stay paused even when their server is available again.
func (b *Browser) attachTransfersLocked(conn *serverConnection) {
	endpoint := transferEndpoint(conn.profile)
	for _, j := range b.transfers {
		if j.store == nil || j.cancel != nil || conn.id == j.broken || j.store.endpoint != endpoint || j.Connection != "" {
			continue
		}
		j.Connection, j.Server = conn.id, conn.profile.Name
		j.bind(conn.session, conn.profile.Protocol)
		if j.State == "waiting" {
			j.State = "queued"
		}
	}
	b.scheduleTransfersLocked()
}

func (j *transferJob) localSource() (fileops.LocalItem, error) {
	if j.store == nil {
		return j.source, nil
	}
	name := filepath.Join(j.Local, j.Name)
	info, err := os.Lstat(name)
	if err != nil {
		return fileops.LocalItem{}, err
	}
	if !info.Mode().IsRegular() || info.Size() != j.Total || !info.ModTime().Equal(j.store.modified) ||
		(j.source.Info != nil && !os.SameFile(info, j.source.Info)) {
		return fileops.LocalItem{}, fileops.ErrSourceChanged
	}
	return fileops.LocalItem{Path: name, Info: info}, nil
}

func (b *Browser) suspendTransfersLocked() {
	b.closingTransfers = true
	for _, j := range b.transfers {
		if j.finished() || j.State == "cancelling" {
			continue
		}
		if j.store == nil {
			j.stop()
			continue
		}
		_ = j.save()
		if j.cancel != nil {
			j.cancel(remote.ErrSuspend)
		} else {
			j.release(false)
		}
	}
}

// Only use a saved login that still identifies the original server.
func (b *Browser) ReconnectTransferServer(id string) (serverView, error) {
	b.mu.Lock()
	var endpoint string
	for _, j := range b.transfers {
		if j.ID == id && j.store != nil && j.State == "waiting" {
			endpoint = j.store.endpoint
			break
		}
	}
	b.mu.Unlock()
	profiles, err := b.workspace.ServerProfiles("list", "", remote.Profile{})
	if err != nil {
		return serverView{}, err
	}
	for _, p := range profiles {
		if transferEndpoint(p) == endpoint && p.CanConnectUnattended() {
			return b.ConnectServer(p, "")
		}
	}
	return serverView{}, errors.New("请登录原服务器，验证通过后将继续传输。")
}
