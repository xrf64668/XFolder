package main

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"xfolder/internal/browser"
	"xfolder/internal/fileops"
	"xfolder/internal/remote"
)

// Use a second filesystem tree as a provider. Hold individual streams open
// so the test can interrupt the whole queue after some children finish.
type treeSession struct {
	testFileSession
	root    string
	started chan string
	allow   chan struct{}
}

func (s *treeSession) location(name string) string {
	return filepath.Join(s.root, filepath.FromSlash(name))
}
func (s *treeSession) EnsureFolder(ctx context.Context, name string) error {
	return os.MkdirAll(s.location(name), 0700)
}
func (s *treeSession) List(ctx context.Context, name string) (remote.Directory, error) {
	entries, err := os.ReadDir(s.location(name))
	view := remote.Directory{Path: name}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			return view, err
		}
		view.Items = append(view.Items, remote.Entry{Name: e.Name(), Directory: e.IsDir(), Regular: info.Mode().IsRegular(), Size: info.Size()})
	}
	return view, err
}

func (s *treeSession) copy(ctx context.Context, local, server string, upload bool) (fileops.Result, error) {
	from, to := s.location(server), local
	if upload {
		from, to = to, from
	}
	if s.started != nil {
		s.started <- server
		select {
		case <-ctx.Done():
			return fileops.Result{}, ctx.Err()
		case <-s.allow:
		}
	}
	return fileops.ReceiveFile(ctx, filepath.Dir(to), filepath.Base(to), func(out *os.File) error {
		in, err := os.Open(from)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(out, in)
		return err
	})
}

func (s *treeSession) Upload(ctx context.Context, item fileops.LocalItem, server string, progress func(int64)) (string, error) {
	res, err := s.copy(ctx, item.Path, server, true)
	if err == nil {
		progress(item.Info.Size())
	}
	return res.Destination, err
}
func (s *treeSession) Download(ctx context.Context, server, target string) (fileops.Result, error) {
	return s.copy(ctx, filepath.Join(target, filepath.Base(server)), server, false)
}

func waitFolderJobs(t *testing.T, b *Browser, ready func([]transferInfo) bool) []transferInfo {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		jobs := b.ServerTransfers()
		if ready(jobs) {
			return jobs
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal(b.ServerTransfers())
	return nil
}

func TestTransferFolderRestart(t *testing.T) {
	for _, upload := range []bool{true, false} {
		name := "download"
		if upload {
			name = "upload"
		}
		t.Run(name, func(t *testing.T) {
			local, server := t.TempDir(), t.TempDir()
			state := filepath.Join(t.TempDir(), "state.json")
			src, dst := server, local
			if upload {
				src, dst = local, server
			}
			files := []string{"资料/a", "资料/b", "资料/c", "资料/d", "资料/内层/a", "资料/内层/.hidden"}
			for _, root := range []string{src, dst} {
				if err := os.MkdirAll(filepath.Join(root, "资料/内层"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Join(src, "资料/空/empty"), 0700); err != nil {
				t.Fatal(err)
			}
			for _, file := range files {
				if err := os.WriteFile(filepath.Join(src, file), []byte(file), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(src, filepath.Join(src, "资料/link")); err != nil {
				t.Log(err)
			}
			launch := func(s *treeSession) (*Browser, string, uint64) {
				w, err := browser.Launch([]string{"--state", state}, [2]string{local, local})
				if err != nil {
					t.Fatal(err)
				}
				snap, err := w.Navigate(0, browser.View, "")
				if err != nil {
					t.Fatal(err)
				}
				b := &Browser{workspace: w}
				b.restoreTransfers()
				v, err := b.registerServer(t.Context(), b.supersedeServerStartup(), remote.Profile{Name: "test"}, s, remote.Directory{Path: "/"})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(b.closeServers)
				return b, v.ID, snap.Revision
			}
			s := &treeSession{root: server, started: make(chan string, 10), allow: make(chan struct{}, 1)}
			b, id, rev := launch(s)
			r := transferRequest{Connection: id, Directory: "/", Revision: rev}
			if upload {
				r.Rows = []int{0}
			} else {
				r.Files = []remote.Entry{{Name: "资料", Directory: true}}
			}
			r.Move = true
			if err := b.StartServerTransfers(r); err == nil {
				t.Fatal("folder move accepted")
			}
			r.Move = false
			if err := b.StartServerTransfers(r); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				select {
				case <-s.started:
				case <-time.After(3 * time.Second):
					t.Fatal("not concurrent", b.ServerTransfers())
				}
			}
			s.allow <- struct{}{}
			waitFolderJobs(t, b, func(jobs []transferInfo) bool {
				for _, j := range jobs {
					if !j.Folder && j.State == "done" {
						return true
					}
				}
				return false
			})
			b.closeServers()
			resumed, _, _ := launch(&treeSession{root: server})
			jobs := waitFolderJobs(t, resumed, func(jobs []transferInfo) bool {
				for _, j := range jobs {
					if j.State != "done" {
						return false
					}
				}
				return true
			})
			var copied int
			for _, j := range jobs {
				if !j.Folder {
					copied++
				}
			}
			if copied != len(files)-1 {
				t.Fatal("completed file replayed or missing children", jobs)
			}
			for _, file := range files {
				if data, err := os.ReadFile(filepath.Join(dst, file)); err != nil || string(data) != file {
					t.Fatal(file, err, string(data))
				}
			}
			if info, err := os.Stat(filepath.Join(dst, "资料/空/empty")); err != nil || !info.IsDir() {
				t.Fatal("empty folder missing", err)
			}
			if _, err := os.Lstat(filepath.Join(dst, "资料/link")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("link followed")
			}
		})
	}
}

func TestTransferFolderRejectsEscape(t *testing.T) {
	s := &treeSession{root: t.TempDir()}
	outside, dir := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "tree")); err != nil {
		t.Skip(err)
	}
	j := &transferJob{transferInfo: transferInfo{Local: dir, Directory: "/", Name: "tree", Folder: true, Relative: "tree"}, session: s}
	if err := s.EnsureFolder(t.Context(), "/tree"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := new(Browser).expandFolder(t.Context(), j, func(int64) {}); !errors.Is(err, fileops.ErrSourceChanged) {
		t.Fatal(err)
	}
	for _, name := range []string{"../x", "/a", ".", "..", "a/b", "a\\b", ""} {
		if transferName(name) {
			t.Fatal(name)
		}
	}
}

// Crash between saving the children and retiring their parent. Replaying
// both would duplicate transfers, and cancelling the parent must discard both.
func TestTransferFolderHandoff(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		src, dst := t.TempDir(), t.TempDir()
		if err := os.Mkdir(filepath.Join(src, "data"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "data", "test"), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
		w, err := browser.Launch([]string{"--state", filepath.Join(t.TempDir(), "state")}, [2]string{dst, dst})
		if err != nil {
			t.Fatal(err)
		}
		b := &Browser{workspace: w}
		_, stop := context.WithCancelCause(t.Context())
		j := &transferJob{transferInfo: transferInfo{ID: rand.Text(), Folder: true, Name: "data", Relative: "data", Local: dst, Directory: "/", State: "running"}, session: &treeSession{root: src}, cancel: stop}
		if err := b.persistBatch(t.Context(), []*transferJob{j}, transferEndpoint(remote.Profile{}), ""); err != nil {
			t.Fatal(err)
		}
		batch, _, _, err := b.expandFolder(t.Context(), j, func(int64) {})
		if err != nil || len(batch) != 1 {
			t.Fatal(batch, err)
		}
		if cancelled {
			j.stop()
		}
		j.release(false)
		batch[0].release(false)
		b.restoreTransfers()
		jobs := b.ServerTransfers()
		if cancelled && len(jobs) != 0 || !cancelled && (len(jobs) != 1 || jobs[0].ID != j.ID) {
			t.Fatal("incorrect restore", jobs)
		}
		b.closeServers()
	}
}
