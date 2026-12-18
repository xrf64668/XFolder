package remote

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"xfolder/internal/fileops"
)

func TestTransferWebDAVCheckpointProgress(t *testing.T) {
	// Interrupt an HTTP response, then resume with a strong validator.
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "PROPFIND":
			w.WriteHeader(http.StatusMultiStatus)
			io.WriteString(w, `<multistatus xmlns="DAV:"><response><href>/file</href><propstat><prop>
				<getcontentlength>8</getcontentlength><getetag>"v1"</getetag>
				</prop><status>HTTP/1.1 200 OK</status></propstat></response></multistatus>`)
		case http.MethodGet:
			w.Header().Set("ETag", `"v1"`)
			switch r.Header.Get("Range") {
			case "":
				w.Header().Set("Content-Length", "8")
				io.WriteString(w, "abc")
			case "bytes=3-":
				w.Header().Set("Content-Range", "bytes 3-7/8")
				w.WriteHeader(http.StatusPartialContent)
				io.WriteString(w, "defgh")
			default:
				t.Errorf("unexpected range %q", r.Header.Get("Range"))
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	base, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := &webdavSession{base: base, http: server.Client()}
	for _, durable := range []bool{false, true} {
		t.Run(fmt.Sprint(durable), func(t *testing.T) {
			target, cache := t.TempDir(), t.TempDir()
			parent := t.Context()
			if durable {
				parent = WithCheckpoint(parent, t.TempDir())
			}
			var samples []string
			ctx := WithTransferProgress(parent, func(n, total int64) {
				samples = append(samples, fmt.Sprintf("%d/%d", n, total))
			})
			if _, err := DownloadFile(ctx, s, "/file", target, cache); err == nil {
				t.Fatal("short response succeeded")
			}
			samples = nil
			if _, err := DownloadFile(ctx, s, "/file", target, cache); err != nil {
				t.Fatal(err)
			}
			if len(samples) < 2 || samples[0] != "3/8" || samples[len(samples)-1] != "8/8" {
				t.Fatal(samples)
			}
			if data, err := os.ReadFile(filepath.Join(target, "file")); err != nil || string(data) != "abcdefgh" {
				t.Fatalf("%q %v", data, err)
			}
		})
	}
}

func TestTransferWebDAVUpload(t *testing.T) {
	data := make([]byte, WebDAVBlockSize+1024)
	rand.Read(data)
	source := filepath.Join(t.TempDir(), "original")
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(source)
	item := fileops.LocalItem{Path: source, Info: info}
	for _, supportsRange := range []bool{false, true} {
		t.Run(fmt.Sprint(supportsRange), func(t *testing.T) {
			var staged []byte
			var interrupted bool
			var uploads int
			var mu sync.Mutex
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				tag := fmt.Sprintf(`"v%d"`, uploads)
				switch r.Method {
				case http.MethodPut:
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
						return
					}
					if r.Header.Get("Content-Range") != "" {
						if r.Header.Get("If-Match") != tag || len(body) != 1024 {
							t.Errorf("invalid partial PUT %v", r.Header)
						}
						if !interrupted {
							interrupted = true
							w.WriteHeader(503)
							return
						}
						if supportsRange {
							staged = append(staged, body...)
						} else {
							staged = body
						}
					} else {
						staged = body
					}
					uploads++
					w.WriteHeader(201)
				case "PROPFIND":
					w.WriteHeader(207)
					fmt.Fprintf(w, `<multistatus xmlns="DAV:"><response><href>%s</href><propstat><prop><getcontentlength>%d</getcontentlength><getetag>%s</getetag></prop><status>HTTP/1.1 200 OK</status></propstat></response></multistatus>`, r.URL.Path, len(staged), tag)
				case "MOVE":
					if !bytes.Equal(staged, data) || r.Header.Get("Overwrite") != "F" || supportsRange && r.Header.Get("If-Match") != tag {
						t.Error("invalid publication")
					}
					w.WriteHeader(201)
				case "DELETE":
					staged = nil
					w.WriteHeader(204)
				}
			}))
			defer server.Close()
			base, _ := url.Parse(server.URL)
			s := &webdavSession{base: base, http: server.Client()}
			dir := t.TempDir()
			if _, err := s.Upload(WithCheckpoint(t.Context(), dir), item, "/target", nil); err == nil {
				t.Fatal("missing interruption")
			}
			start := int64(-1)
			var once sync.Once
			_, err := s.Upload(WithCheckpoint(t.Context(), dir), item, "/target", func(n int64) { once.Do(func() { start = n }) })
			mu.Lock()
			defer mu.Unlock()
			if WebDAVRequiresRestart(dir) == supportsRange {
				t.Fatal("wrong restart mode")
			}
			if err != nil || start != WebDAVBlockSize || supportsRange && uploads != 2 || !supportsRange && uploads != 3 {
				t.Fatalf("resumed at %d, uploads %d, %v", start, uploads, err)
			}
		})
	}
}

func TestTransferWebDAVFolder(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "MKCOL":
			if r.URL.Path == "/docs/空目录" {
				w.WriteHeader(http.StatusCreated)
				return
			}
			w.WriteHeader(http.StatusMethodNotAllowed)
		case "PROPFIND":
			if r.Header.Get("Depth") != "0" {
				t.Error("unexpected depth")
			}
			resource := ""
			if r.URL.Path == "/docs" {
				resource = "<collection/>"
			}
			w.WriteHeader(http.StatusMultiStatus)
			fmt.Fprintf(w, `<multistatus xmlns="DAV:"><response><href>%s</href><propstat><prop><resourcetype>%s</resourcetype></prop><status>HTTP/1.1 200 OK</status></propstat></response></multistatus>`, r.URL.Path, resource)
		default:
			t.Errorf("unexpected request %s", r.Method)
		}
	}))
	defer server.Close()
	base, _ := url.Parse(server.URL)
	s := &webdavSession{base: base, http: server.Client()}
	for _, name := range []string{"/docs", "/docs/空目录"} {
		if err := EnsureFolder(t.Context(), s, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := EnsureFolder(t.Context(), s, "/file"); err != os.ErrExist {
		t.Fatal(err)
	}
}
