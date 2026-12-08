package remote

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/webdav"

	"xfolder/internal/fileops"
)

func TestWebDAVResumesInterruptedDownload(t *testing.T) {
	const version = `"strong-version"`
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PROPFIND" {
			w.WriteHeader(207)
			io.WriteString(w, `<d:multistatus xmlns:d="DAV:"><d:response><d:href>/dav/report.txt</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>10</d:getcontentlength><d:getetag>"strong-version"</d:getetag></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
			return
		}
		if r.Method != "GET" || r.Header.Get("If-Match") != version {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		w.Header().Set("ETag", version)
		switch r.Header.Get("Range") {
		case "":
			w.Header().Set("Content-Length", "10")
			io.WriteString(w, "abcd")
		case "bytes=4-":
			w.Header().Set("Content-Range", "bytes 4-9/10")
			w.WriteHeader(http.StatusPartialContent)
			io.WriteString(w, "efghij")
		default:
			t.Error("wrong resume offset:", r.Header.Get("Range"))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		}
	}))
	defer server.Close()
	url, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	session := &webdavSession{base: url, http: server.Client()}
	target, cache := t.TempDir(), t.TempDir()
	ctx := context.Background()
	const source = "/dav/report.txt"
	if _, err := DownloadFile(ctx, session, source, target, cache); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("interrupted download: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "report.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published an incomplete download: %v", err)
	}
	// Reconstructing the client verifies that a retry can use the persisted checkpoint.
	session = &webdavSession{base: url, http: server.Client()}
	if _, err := DownloadFile(ctx, session, source, target, cache); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(target, "report.txt"))
	if err != nil || string(data) != "abcdefghij" {
		t.Fatalf("resumed file: %q, %v", data, err)
	}
	if files, err := os.ReadDir(cache); err != nil || len(files) != 0 {
		t.Fatalf("checkpoint retained after successful publish: %v, %v", files, err)
	}
	if _, err := DownloadFile(ctx, session, source, target, cache); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing destination was not refused: %v", err)
	}
}

func TestWebDAVResumesCancelledDownload(t *testing.T) {
	const version = `"stable-binary-version"`
	const source = "/dav/report.bin"
	const firstSize = 128 << 10
	data := bytes.Repeat([]byte{0x03, 0x80, 0x40, 0x00}, 8<<20)
	size := len(data)
	firstSent := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PROPFIND" {
			w.WriteHeader(http.StatusMultiStatus)
			io.WriteString(w, `<d:multistatus xmlns:d="DAV:"><d:response><d:href>`+source+`</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>`+strconv.Itoa(size)+`</d:getcontentlength><d:getetag>`+version+`</d:getetag></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
			return
		}
		if r.Method != http.MethodGet || r.Header.Get("If-Match") != version {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		w.Header().Set("ETag", version)
		switch header := r.Header.Get("Range"); header {
		case "":
			w.Header().Set("Content-Length", strconv.Itoa(size))
			w.Write(data[:firstSize])
			w.(http.Flusher).Flush()
			close(firstSent)
			<-r.Context().Done()
		case "bytes=" + strconv.Itoa(firstSize) + "-":
			w.Header().Set("Content-Length", strconv.Itoa(size-firstSize))
			w.Header().Set("Content-Range", "bytes "+strconv.Itoa(firstSize)+"-"+strconv.Itoa(size-1)+"/"+strconv.Itoa(size))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(data[firstSize:])
		default:
			t.Error("wrong resume offset:", header)
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		}
	}))
	defer server.Close()
	base, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	target, cache := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := DownloadFile(ctx, &webdavSession{base: base, http: server.Client()}, source, target, cache)
		result <- err
	}()
	select {
	case <-firstSent:
	case <-ctx.Done():
		t.Fatal("the server did not start the first response")
	}
	for {
		files, err := os.ReadDir(cache)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 1 {
			info, err := files[0].Info()
			if err == nil && info.Size() == firstSize {
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("the response was not written to the local checkpoint")
		case <-time.After(5 * time.Millisecond):
		}
	}
	start := time.Now()
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled download: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("download did not stop after cancellation")
	}
	t.Logf("cancelled after writing %d bytes in %s", firstSize, time.Since(start))
	filename := filepath.Join(target, "report.bin")
	if _, err := os.Stat(filename); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published a cancelled download: %v", err)
	}
	retry, finish := context.WithTimeout(context.Background(), 30*time.Second)
	defer finish()
	if _, err := DownloadFile(retry, &webdavSession{base: base, http: server.Client()}, source, target, cache); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(filename)
	if err != nil || !bytes.Equal(contents, data) {
		t.Fatalf("resumed bytes differ: %d, %v", len(contents), err)
	}
	files, err := os.ReadDir(cache)
	if err != nil || len(files) != 0 {
		t.Fatalf("checkpoint retained after publish: %v, %v", files, err)
	}
}

func TestWebDAVTextSaveRefusesConcurrentChangeAndUnconditionalServer(t *testing.T) {
	root := t.TempDir()
	filename := filepath.Join(root, "report.txt")
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(filename, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		content, err := os.ReadFile(filename)
		if err != nil || string(content) != want {
			t.Fatalf("remote has %q, %v, want %q", content, err, want)
		}
		if files, err := os.ReadDir(root); err != nil || len(files) != 1 {
			t.Fatalf("write check left staging data: %v, %v", files, err)
		}
	}
	handler := &webdav.Handler{Prefix: "/dav", FileSystem: webdav.Dir(root), LockSystem: webdav.NewMemLS()}
	serve := func(enforce bool) *webdavSession {
		t.Helper()
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if enforce && r.Method == http.MethodPut && r.Header.Get("If-Match") != "" {
				head := r.Clone(r.Context())
				head.Method = http.MethodHead
				head.Header = make(http.Header)
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, head)
				if r.Header.Get("If-Match") != recorder.Header().Get("ETag") {
					w.WriteHeader(http.StatusPreconditionFailed)
					return
				}
			}
			if enforce && r.Method == http.MethodPut && !strings.Contains(r.URL.Path, ".xfolder-edit-check-") {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, r)
				if response.Code == http.StatusCreated {
					w.WriteHeader(http.StatusNoContent)
				} else {
					w.WriteHeader(response.Code)
				}
				return
			}
			handler.ServeHTTP(w, r)
		}))
		t.Cleanup(server.Close)
		base, err := url.Parse(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		return &webdavSession{base: base, http: server.Client()}
	}
	ctx := context.Background()
	write("first draft")
	session := serve(true)
	edit, original, err := BeginTextEdit(ctx, session, "/dav/report.txt")
	if err != nil || original != "first draft" {
		t.Fatalf("open text: %q, %v", original, err)
	}
	if err := edit.Save(ctx, session, "saved text"); err != nil {
		t.Fatal(err)
	}
	check("saved text")
	edit, _, err = BeginTextEdit(ctx, session, "/dav/report.txt")
	if err != nil {
		t.Fatal(err)
	}
	write("concurrent writer changed the bytes")
	if err := edit.Save(ctx, session, "local draft"); err == nil {
		t.Fatal("overwrote a newer server version")
	}
	check("concurrent writer changed the bytes")

	unconditional := serve(false)
	edit, _, err = BeginTextEdit(ctx, unconditional, "/dav/report.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := edit.Save(ctx, unconditional, "local draft"); err == nil || !strings.Contains(err.Error(), "conditional writes") {
		t.Fatalf("server without conditional updates was allowed: %v", err)
	}
	check("concurrent writer changed the bytes")
}

func TestWebDAVFilesAndExclusiveMove(t *testing.T) {
	local, server := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(server, "remote file.txt"), []byte("remote bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := &webdav.Handler{Prefix: "/dav", FileSystem: webdav.Dir(server), LockSystem: webdav.NewMemLS()}
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		if user != "tester" || pass != "fixture" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer endpoint.Close()
	base, err := url.Parse(endpoint.URL)
	if err != nil {
		t.Fatal(err)
	}
	session := &webdavSession{base: base, http: endpoint.Client(), user: "tester", password: "fixture"}
	ctx := context.Background()
	list, err := session.List(ctx, "/dav")
	if err != nil || len(list.Items) != 1 || list.Items[0].Name != "remote file.txt" {
		t.Fatalf("listing: %+v %v", list, err)
	}
	if prefix, err := session.ReadPrefix(ctx, "/dav/remote file.txt", 6); err != nil || string(prefix) != "remote" {
		t.Fatalf("preview prefix: %q %v", prefix, err)
	}
	if _, err := session.Download(ctx, "/dav/remote file.txt", local); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(local, "upload.txt")
	if err := os.WriteFile(path, []byte("upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	item := fileops.LocalItem{Path: path, Info: info}
	if _, err := session.Upload(ctx, item, "/dav/remote file.txt"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("remote conflict: %v", err)
	}
	if _, err := session.Upload(ctx, item, "/dav/upload.txt"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		filepath.Join(local, "remote file.txt"): "remote bytes", filepath.Join(server, "remote file.txt"): "remote bytes",
		filepath.Join(server, "upload.txt"): "upload",
	} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("%s: %q %v", path, data, err)
		}
	}
	if entries, err := os.ReadDir(server); err != nil || len(entries) != 2 {
		t.Fatalf("unexpected staging data: %v %v", entries, err)
	}
}

func TestCopyBetweenRemoteConnections(t *testing.T) {
	sourceDir, targetDir, staging := t.TempDir(), t.TempDir(), t.TempDir()
	sourcePath, targetPath := filepath.Join(sourceDir, "report.txt"), filepath.Join(targetDir, "report.txt")
	write := func(name, contents string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name, contents string) {
		t.Helper()
		if data, err := os.ReadFile(name); err != nil || string(data) != contents {
			t.Fatalf("%s: got %q %v, want %q", name, data, err, contents)
		}
	}
	serve := func(directory string) *webdavSession {
		t.Helper()
		endpoint := httptest.NewTLSServer(&webdav.Handler{Prefix: "/dav", FileSystem: webdav.Dir(directory), LockSystem: webdav.NewMemLS()})
		t.Cleanup(endpoint.Close)
		base, err := url.Parse(endpoint.URL)
		if err != nil {
			t.Fatal(err)
		}
		return &webdavSession{base: base, http: endpoint.Client()}
	}
	write(sourcePath, "original source")
	write(targetPath, "existing destination")
	source, target := serve(sourceDir), serve(targetDir)
	ctx := context.Background()
	if _, err := CopyFile(ctx, source, target, "/dav/report.txt", "/dav", staging); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing destination was not refused: %v", err)
	}
	check(sourcePath, "original source")
	check(targetPath, "existing destination")
	if err := os.Remove(targetPath); err != nil {
		t.Fatal(err)
	}
	if destination, err := CopyFile(ctx, source, target, "/dav/report.txt", "/dav", staging); destination != "/dav/report.txt" || err != nil {
		t.Fatalf("copy failed: %q %v", destination, err)
	}
	check(sourcePath, "original source")
	check(targetPath, "original source")
	if _, err := CopyFile(ctx, source, target, "/dav/report.txt", "/dav/missing", staging); err == nil {
		t.Fatal("accepted a missing destination folder")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := CopyFile(cancelled, source, target, "/dav/report.txt", "/dav", staging); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if items, err := os.ReadDir(staging); err != nil || len(items) != 0 {
		t.Fatalf("unexpected local staging data: %v %v", items, err)
	}
	if items, err := os.ReadDir(targetDir); err != nil || len(items) != 1 {
		t.Fatalf("unexpected remote staging data: %v %v", items, err)
	}
}
