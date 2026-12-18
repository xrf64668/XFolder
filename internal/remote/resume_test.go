package remote

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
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
	target, cache := t.TempDir(), t.TempDir()
	var samples []string
	ctx := WithTransferProgress(context.Background(), func(n, total int64) {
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
}
