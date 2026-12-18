package remote

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"xfolder/internal/fileops"
)

// MoveWithin preserves the name and refuses an existing destination.
func MoveWithin(ctx context.Context, session FileSession, source, targetDir string) (string, error) {
	if !path.IsAbs(source) || !path.IsAbs(targetDir) || strings.ContainsAny(source+targetDir, "\\\x00") ||
		source == "/" || path.Clean(source) != source {
		return "", errors.New("invalid remote move path")
	}
	target := path.Join(targetDir, path.Base(source))
	if source == target {
		return "", os.ErrExist
	}
	return target, renameRemote(ctx, session, source, target)
}

func renameRemote(ctx context.Context, session FileSession, source, target string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch server := session.(type) {
	case *Session:
		defer server.cancelWith(ctx)()
		return server.client.Rename(source, target)
	case *webdavSession:
		response, err := server.send(ctx, "MOVE", source, nil, map[string]string{
			"Destination": server.address(target), "Overwrite": "F",
		}, 0)
		if err != nil {
			return err
		}
		response.Body.Close()
		if response.StatusCode == http.StatusCreated || response.StatusCode == http.StatusNoContent {
			return nil
		}
		return davError(response.StatusCode, "move")
	default:
		return errors.New("the remote provider has no exclusive move operation")
	}
}

func CanMove(session FileSession) bool {
	switch session.(type) {
	case *Session, *webdavSession:
		return true
	}
	return false
}

// RetainRemoteFile parks an original beside its previous location after a verified transfer.
func RetainRemoteFile(ctx context.Context, session FileSession, source string) (string, error) {
	target := path.Join(path.Dir(source), ".xfolder-recovery-"+strings.ToLower(rand.Text())+"-"+path.Base(source))
	if err := renameRemote(ctx, session, source, target); err != nil {
		return "", fmt.Errorf("the destination was copied; the original could not be moved to recovery: %w", err)
	}
	return target, nil
}

func UploadFile(ctx context.Context, target FileSession, source fileops.LocalItem, destination string) (string, error) {
	return UploadFileWithProgress(ctx, target, source, destination, nil)
}

type uploadReader struct {
	ctx      context.Context
	input    io.Reader
	sent     int64
	progress func(int64)
}

func uploadBody(ctx context.Context, input io.Reader, progress func(int64)) io.Reader {
	if progress == nil {
		return input
	}
	return &uploadReader{ctx: ctx, input: input, progress: progress}
}
func (r *uploadReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.input.Read(p)
	if n > 0 {
		r.sent += int64(n)
		r.progress(r.sent)
		if cancelled := r.ctx.Err(); cancelled != nil {
			return 0, cancelled
		}
	}
	return n, err
}

// UploadFileWithProgress reports bytes streamed to the provider. Only a
// successful return confirms publication, even after the last byte is read.
func UploadFileWithProgress(ctx context.Context, target FileSession, source fileops.LocalItem, destination string, progress func(int64)) (string, error) {
	location, err := target.Upload(ctx, source, destination, progress)
	if err != nil {
		return "", err
	}
	if location == "" {
		location = destination
	}
	return location, nil
}

// CopyFile relays a regular file through a private local staging directory.
func CopyFile(ctx context.Context, source, target FileSession, sourcePath, targetDir, stagingParent string) (destination string, copyErr error) {
	if !path.IsAbs(sourcePath) || !path.IsAbs(targetDir) || strings.ContainsRune(sourcePath+targetDir, 0) {
		return "", errors.New("remote file and destination folder must be absolute paths")
	}
	name := path.Base(sourcePath)
	if name == "/" || name == "." || name == ".." || strings.ContainsRune(name, '\\') {
		return "", errors.New("invalid remote file name")
	}
	stage, err := os.MkdirTemp(stagingParent, ".xfolder-server-copy-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err := os.RemoveAll(stage); err != nil {
			copyErr = errors.Join(copyErr, fmt.Errorf("could not clean up local staging folder %s: %w", stage, err))
		}
	}()
	if _, err := source.Download(ctx, sourcePath, stage); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	localPath := filepath.Join(stage, name)
	info, err := os.Lstat(localPath)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("the downloaded file is not a regular file")
	}
	return UploadFile(ctx, target, fileops.LocalItem{Path: localPath, Info: info}, path.Join(targetDir, name))
}

type transferProgressKey struct{}

// WithTransferProgress marks an independently cancellable background transfer.
// The callback can block to pause the stream and must unblock on cancellation.
func WithTransferProgress(ctx context.Context, progress func(int64, int64)) context.Context {
	return context.WithValue(ctx, transferProgressKey{}, progress)
}

func transferProgress(ctx context.Context) func(int64, int64) {
	fn, _ := ctx.Value(transferProgressKey{}).(func(int64, int64))
	return fn
}

type downloadWriter struct {
	ctx            context.Context
	output         io.Writer
	written, total int64
	progress       func(int64, int64)
}

func downloadOutput(ctx context.Context, output io.Writer, offset, total int64) io.Writer {
	fn := transferProgress(ctx)
	if fn == nil {
		return output
	}
	fn(offset, total)
	return &downloadWriter{ctx, output, offset, total, fn}
}

func (w *downloadWriter) Write(data []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.output.Write(data)
	w.written += int64(n)
	w.progress(w.written, w.total)
	if err == nil {
		err = w.ctx.Err()
	}
	return n, err
}
