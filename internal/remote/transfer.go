package remote

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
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
	location, err := target.Upload(ctx, source, destination)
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
