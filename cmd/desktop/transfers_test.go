package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xfolder/internal/browser"
	"xfolder/internal/fileops"
	"xfolder/internal/remote"
)

type controlledSession struct {
	testFileSession
	started chan string
	step    chan struct{}
}

func (s *controlledSession) Upload(ctx context.Context, item fileops.LocalItem, dest string, progress func(int64)) (string, error) {
	progress(1)
	s.started <- dest
	select {
	case <-s.step:
		progress(2)
	case <-ctx.Done():
		return "", ctx.Err()
	}
	progress(item.Info.Size())
	return "", ctx.Err()
}

func (s *controlledSession) Download(ctx context.Context, source, target string) (fileops.Result, error) {
	s.started <- filepath.Join(target, filepath.Base(source))
	<-ctx.Done()
	return fileops.Result{}, ctx.Err()
}

func TestTransferQueue(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("contents"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	w, err := browser.Launch([]string{"--state", filepath.Join(t.TempDir(), "state.json")}, [2]string{dir, dir})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := w.Navigate(0, browser.View, "")
	if err != nil {
		t.Fatal(err)
	}
	b := &Browser{workspace: w}
	defer b.closeServers()
	s := &controlledSession{started: make(chan string, 6), step: make(chan struct{}, 3)}
	v, err := b.registerServer(t.Context(), b.supersedeServerStartup(), remote.Profile{Name: "one"}, s, remote.Directory{Path: "/start"})
	if err != nil {
		t.Fatal(err)
	}
	req := transferRequest{Connection: v.ID, Directory: "/start", Revision: snapshot.Revision, Rows: []int{0, 1, 2}}
	if err := b.StartServerTransfers(req); err != nil {
		t.Fatal(err)
	}
	started := func() string {
		t.Helper()
		select {
		case name := <-s.started:
			return name
		case <-time.After(3 * time.Second):
			t.Fatal("missing transfer")
			return ""
		}
	}
	for range 3 {
		started()
	}
	req.Rows = nil
	req.Files = []remote.Entry{{Name: "d", Regular: true}, {Name: "../invalid", Regular: true}}
	if err := b.StartServerTransfers(req); err == nil || len(b.ServerTransfers()) != 3 {
		t.Fatal("partial invalid batch")
	}
	req.Files[1].Name = "e"
	if err := b.StartServerTransfers(req); err != nil {
		t.Fatal(err)
	}
	jobs := b.ServerTransfers()
	if len(jobs) != 5 || jobs[3].State != "queued" || jobs[4].State != "queued" {
		t.Fatal(jobs)
	}
	control := func(i int, action string) {
		t.Helper()
		if err := b.ControlServerTransfer(jobs[i].ID, action); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(i int, state string) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			if b.ServerTransfers()[i].State == state {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("expected %d %s: %+v", i, state, b.ServerTransfers())
	}
	if _, err := b.ListServer("/other"); err != nil {
		t.Fatal(err)
	}
	control(4, "pause")
	for i := range 3 {
		control(i, "pause")
	}
	for range 3 {
		s.step <- struct{}{}
	}
	if name := started(); name != filepath.Join(dir, "d") {
		t.Fatal(name)
	}
	control(4, "cancel")
	control(3, "cancel")
	wait(3, "cancelled")
	wait(4, "cancelled")
	control(0, "resume")
	control(1, "cancel")
	wait(0, "done")
	wait(1, "cancelled")
	if jobs := b.ServerTransfers(); jobs[0].Destination != "/start/a" || jobs[0].Bytes != 8 || jobs[2].State != "paused" {
		t.Fatal(jobs)
	}
	if err := b.ControlServerTransfer("", "clear"); err != nil || len(b.ServerTransfers()) != 1 {
		t.Fatal("clear removed active job")
	}
	b.DisconnectServer(v.ID)
	wait(0, "cancelled")
	if b.ServerTransfers()[0].Error != context.Canceled.Error() {
		t.Fatal("paused task not cancelled")
	}
}

func TestTransferRestoreAfterExit(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("sample"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(t.TempDir(), "browser.json")
	launch := func() *Browser {
		w, err := browser.Launch([]string{"--state", state}, [2]string{dir, dir})
		if err != nil {
			t.Fatal(err)
		}
		b := &Browser{workspace: w}
		b.restoreTransfers()
		return b
	}
	original := launch()
	snapshot, err := original.workspace.Navigate(0, browser.View, "")
	if err != nil {
		t.Fatal(err)
	}
	p := remote.Profile{Name: "test", Host: "example.test", User: "dev", Port: 22, Fingerprint: "first-key", Credential: "secret-reference"}
	register := func(b *Browser, p remote.Profile) (string, *controlledSession) {
		s := &controlledSession{started: make(chan string, 8), step: make(chan struct{}, 8)}
		v, err := b.registerServer(t.Context(), b.supersedeServerStartup(), p, s, remote.Directory{Path: "/target"})
		if err != nil {
			t.Fatal(err)
		}
		return v.ID, s
	}
	id, provider := register(original, p)
	req := transferRequest{Connection: id, Directory: "/target", Revision: snapshot.Revision, Rows: []int{0, 1, 2}}
	if err = original.StartServerTransfers(req); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		select {
		case <-provider.started:
		case <-time.After(2 * time.Second):
			t.Fatal("did not start")
		}
	}
	jobs := original.ServerTransfers()
	if err = original.ControlServerTransfer(jobs[1].ID, "pause"); err != nil {
		t.Fatal(err)
	}
	if err = original.ControlServerTransfer(jobs[2].ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	other := launch()
	if len(other.ServerTransfers()) != 0 {
		t.Fatal("duplicate claim")
	}
	other.closeServers()
	original.closeServers()
	files, _ := filepath.Glob(filepath.Join(original.workspace.TransferDirectory(), "*", "task.json"))
	if len(files) != 2 {
		t.Fatal("expected 2 persisted jobs", files)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil || strings.Contains(string(data), p.Credential) || strings.Contains(string(data), id) {
			t.Fatal("session or credential in task", err)
		}
	}
	b := launch()
	defer b.closeServers()
	if len(b.ServerTransfers()) != 2 {
		t.Fatal("not restored", b.ServerTransfers())
	}
	changed := p
	changed.Fingerprint = "different-key"
	register(b, changed)
	for _, j := range b.ServerTransfers() {
		if j.Connection != "" || j.Bytes != 1 {
			t.Fatal("wrong endpoint or offset", j)
		}
	}
	p.Name = "renamed"
	_, s := register(b, p)
	select {
	case name := <-s.started:
		if name != "/target/a" {
			t.Fatal(name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not resumed", b.ServerTransfers())
	}
	if err := os.WriteFile(filepath.Join(dir, "b"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = b.ControlServerTransfer(jobs[1].ID, "resume"); err != nil {
		t.Fatal(err)
	}
	s.step <- struct{}{}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		states := map[string]string{}
		for _, j := range b.ServerTransfers() {
			states[j.Name] = j.State
		}
		if states["a"] == "done" && states["b"] == "failed" {
			if len(launch().ServerTransfers()) != 0 {
				t.Fatal("finished jobs reappeared")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal(b.ServerTransfers())
}
