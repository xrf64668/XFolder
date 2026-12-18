package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"xfolder/internal/fileops"
)

func DownloadFile(ctx context.Context, session FileSession, source, target, cache string) (fileops.Result, error) {
	server, resumable := session.(*webdavSession)
	if !resumable || cache == "" {
		return session.Download(ctx, source, target)
	}
	properties, err := server.properties(ctx, source, "0")
	if err != nil {
		return fileops.Result{}, err
	}
	item, ok := properties[path.Clean(source)]
	size, sizeErr := strconv.ParseInt(item.Length, 10, 64)
	if !ok || item.Resource.Collection != nil || !strongETag(item.ETag) || sizeErr != nil || size <= 0 || size == math.MaxInt64 {
		return session.Download(ctx, source, target)
	}
	if _, err := os.Lstat(filepath.Join(target, path.Base(source))); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			err = os.ErrExist
		}
		return fileops.Result{}, err
	}
	return server.downloadRanges(ctx, source, target, cache, item.ETag, size)
}

func (s *webdavSession) downloadRanges(ctx context.Context, source, target, cache, version string, size int64) (fileops.Result, error) {
	if err := os.MkdirAll(cache, 0700); err != nil {
		return fileops.Result{}, err
	}
	root, err := os.OpenRoot(cache)
	if err != nil {
		return fileops.Result{}, err
	}
	defer root.Close()
	trimDownloadCache(root, time.Now().Add(-7*24*time.Hour))
	digest := sha256.Sum256([]byte(s.address(source) + "\x00" + s.user + "\x00" + target + "\x00" +
		version + "\x00" + strconv.FormatInt(size, 10)))
	checkpoint := hex.EncodeToString(digest[:]) + ".part"
	var job *os.File
	if dir := checkpointDir(ctx); dir != "" {
		// A durable task already holds an exclusive lease. Write directly to
		// the versioned part so an abrupt exit does not lose the in-flight file.
		job, err = openPartial(filepath.Join(dir, checkpoint))
		if err != nil {
			return fileops.Result{}, err
		}
	} else {
		job, err = os.CreateTemp(cache, ".download-")
		if err != nil {
			return fileops.Result{}, err
		}
		name := filepath.Base(job.Name())
		job.Close()
		defer root.Remove(name)
		if info, err := root.Lstat(checkpoint); err == nil && info.Mode().IsRegular() {
			// Claim the checkpoint so overlapping windows never append to the same file.
			_ = root.Rename(checkpoint, name)
		}
		job, err = root.OpenFile(name, os.O_RDWR, 0600)
		if err != nil {
			return fileops.Result{}, err
		}
	}
	defer job.Close()
	name := filepath.Base(job.Name())
	offset, err := job.Seek(0, io.SeekEnd)
	if err != nil {
		return fileops.Result{}, err
	}
	if offset >= size {
		if err := job.Truncate(0); err != nil {
			return fileops.Result{}, err
		}
		offset = 0
	}
	headers := map[string]string{"If-Match": version, "Accept-Encoding": "identity"}
	if offset > 0 {
		headers["Range"] = fmt.Sprintf("bytes=%d-", offset)
	}
	if _, err := job.Seek(offset, io.SeekStart); err != nil {
		return fileops.Result{}, err
	}
	preserve := func(written int64) {
		if name != checkpoint && written > 0 && written < size && job.Sync() == nil && job.Close() == nil {
			_ = root.Rename(name, checkpoint)
		}
	}
	response, err := s.send(ctx, http.MethodGet, source, nil, headers, 0)
	if err != nil {
		preserve(offset)
		return fileops.Result{}, err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		if offset > 0 {
			if err := job.Truncate(0); err != nil {
				return fileops.Result{}, err
			}
			if _, err := job.Seek(0, io.SeekStart); err != nil {
				return fileops.Result{}, err
			}
			offset = 0
		}
	case http.StatusPartialContent:
		want := fmt.Sprintf("bytes %d-%d/%d", offset, size-1, size)
		if offset == 0 || response.Header.Get("Content-Range") != want {
			preserve(offset)
			return fileops.Result{}, errors.New("the WebDAV server returned the wrong byte range")
		}
	default:
		return fileops.Result{}, davError(response.StatusCode, "resume download")
	}
	if response.Header.Get("ETag") != version {
		if offset == 0 && response.Header.Get("ETag") == "" && response.StatusCode == http.StatusOK {
			response.Body.Close()
			return s.Download(ctx, source, target)
		}
		return fileops.Result{}, fileops.ErrSourceChanged
	}
	written, err := io.Copy(downloadOutput(ctx, job, offset, size), io.LimitReader(response.Body, size-offset+1))
	if err != nil || written+offset < size {
		preserve(written + offset)
		return fileops.Result{}, errors.Join(io.ErrUnexpectedEOF, err)
	}
	if written+offset != size {
		return fileops.Result{}, fileops.ErrSourceChanged
	}
	if _, err := job.Seek(0, io.SeekStart); err != nil {
		return fileops.Result{}, err
	}
	return fileops.ReceiveFile(ctx, target, path.Base(source), func(output *os.File) error {
		_, err := io.Copy(output, job)
		return err
	})
}

func trimDownloadCache(root *os.Root, olderThan time.Time) {
	folder, err := root.Open(".")
	if err != nil {
		return
	}
	defer folder.Close()
	for {
		items, err := folder.ReadDir(128)
		for _, item := range items {
			hash, ok := strings.CutSuffix(item.Name(), ".part")
			if !ok || len(hash) != 2*sha256.Size || !item.Type().IsRegular() {
				continue
			}
			if _, err := hex.DecodeString(hash); err != nil {
				continue
			}
			if info, err := item.Info(); err == nil && info.ModTime().Before(olderThan) {
				_ = root.Remove(item.Name())
			}
		}
		if err != nil {
			return
		}
	}
}
