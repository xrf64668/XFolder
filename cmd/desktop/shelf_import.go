package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"xfolder/internal/browser"
	"xfolder/internal/fileops"
)

func (b *Browser) AddWebToShelf(address string) ([]browser.ShelfItem, error) {
	uri, err := url.Parse(strings.TrimSpace(address))
	if err != nil || uri.Scheme != "https" || uri.Hostname() == "" || uri.User != nil {
		return nil, errors.New("use an HTTPS file URL without embedded credentials")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return nil, err
	}
	defer finish()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, uri.String(), nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, earlier []*http.Request) error {
		if len(earlier) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil {
			return errors.New("invalid file redirect")
		}
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("the URL did not return a downloadable file")
	}
	name := path.Base(response.Request.URL.Path)
	if name == "." || name == "/" {
		name = "download"
	}
	return b.collectShelfBytes(ctx, name, response.Body)
}

func (b *Browser) AddClipboardToShelf() ([]browser.ShelfItem, error) {
	if paths := clipboardFiles(); len(paths) != 0 {
		return b.workspace.ChangeShelf("add", 0, 0, nil, paths)
	}
	image := clipboardImage()
	if len(image) > 0 {
		return b.collectShelfBytes(context.Background(), "Clipboard.png", bytes.NewReader(image))
	}
	text, err := wailsruntime.ClipboardGetText(b.ctx)
	if err != nil {
		return nil, err
	}
	paths := clipboardTextPaths(text)
	if len(paths) == 0 {
		return nil, errors.New("the clipboard does not contain file paths, file URLs or a supported image")
	}
	return b.workspace.ChangeShelf("add", 0, 0, nil, paths)
}

func clipboardTextPaths(text string) []string {
	var paths []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !filepath.IsAbs(line) {
			line = strings.TrimSpace(line)
		}
		if !filepath.IsAbs(line) {
			u, err := url.Parse(line)
			if err != nil || u.Scheme != "file" || u.User != nil || u.Host != "" && !strings.EqualFold(u.Host, "localhost") || u.RawQuery != "" || u.Fragment != "" {
				return nil
			}
			line = u.Path
			if runtime.GOOS == "windows" && len(line) >= 3 && line[0] == '/' && line[2] == ':' {
				line = line[1:]
			}
			line = filepath.FromSlash(line)
		}
		if !filepath.IsAbs(line) || strings.ContainsRune(line, 0) {
			return nil
		}
		paths = append(paths, line)
	}
	return paths
}

func (b *Browser) AddRemoteToShelf(directory, name string) ([]browser.ShelfItem, error) {
	if !path.IsAbs(directory) || path.Base(name) != name || name == "." || name == ".." || strings.ContainsRune(name, 0) {
		return nil, errors.New("invalid remote file path")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return nil, err
	}
	defer finish()
	session, err := b.activeServer()
	if err != nil {
		return nil, err
	}
	cache, err := b.workspace.ShelfCacheFolder()
	if err != nil {
		return nil, err
	}
	result, err := session.Download(ctx, path.Join(directory, name), cache)
	if err != nil {
		_ = os.Remove(cache)
		return nil, err
	}
	return b.workspace.ImportShelfFile(result.Destination)
}

func (b *Browser) collectShelfBytes(ctx context.Context, filename string, input io.Reader) ([]browser.ShelfItem, error) {
	cache, err := b.workspace.ShelfCacheFolder()
	if err != nil {
		return nil, err
	}
	result, err := fileops.ReceiveFile(ctx, cache, filepath.Base(filename), func(output *os.File) error {
		const maxShelfImport = 64 << 20
		n, err := io.Copy(output, io.LimitReader(input, maxShelfImport+1))
		if n > maxShelfImport {
			return errors.New("shelf imports are limited to 64 MiB")
		}
		return err
	})
	if err != nil {
		_ = os.Remove(cache)
		return nil, err
	}
	return b.workspace.ImportShelfFile(result.Destination)
}
