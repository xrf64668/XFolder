package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"

	"xfolder/internal/fileops"
)

// A checkpoint directory is private to one persisted task and locked by the
// desktop process. Never trust the UI byte counter as a seek position.
type checkpointKey struct{}

func WithCheckpoint(ctx context.Context, directory string) context.Context {
	return context.WithValue(ctx, checkpointKey{}, directory)
}
func checkpointDir(ctx context.Context) string {
	dir, _ := ctx.Value(checkpointKey{}).(string)
	return dir
}

var ErrSuspend = errors.New("transfer suspended")

func sameBoundary(a, b io.ReaderAt, offset int64) error {
	// Validate the join even on servers with coarse modification timestamps.
	n := min(offset, 32<<10)
	left, right := make([]byte, n), make([]byte, n)
	if _, err := a.ReadAt(left, offset-n); err != nil {
		return err
	}
	if _, err := b.ReadAt(right, offset-n); err != nil {
		return err
	}
	if !bytes.Equal(left, right) {
		return fileops.ErrSourceChanged
	}
	return nil
}

// Bind a partial download to a particular version before accepting any bytes.
// Only publish via ReceiveFile, so an existing destination is never replaced.
func receivePartial(ctx context.Context, source, target, version string, size int64, read func(*os.File, int64, io.Writer) error) (fileops.Result, error) {
	dir := checkpointDir(ctx)
	if _, err := os.Lstat(filepath.Join(target, path.Base(source))); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			err = os.ErrExist
		}
		return fileops.Result{}, err
	}
	meta := filepath.Join(dir, "version")
	saved, err := os.ReadFile(meta)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.WriteFile(meta, []byte(version), 0600); err != nil {
			return fileops.Result{}, err
		}
	} else if err != nil {
		return fileops.Result{}, err
	} else if string(saved) != version {
		return fileops.Result{}, fileops.ErrSourceChanged
	}
	part := filepath.Join(dir, "download.part")
	f, err := openPartial(part)
	if err != nil {
		return fileops.Result{}, err
	}
	defer f.Close()
	offset, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return fileops.Result{}, err
	}
	if offset > size {
		return fileops.Result{}, fileops.ErrSourceChanged
	}
	out := downloadOutput(ctx, f, offset, size)
	if err := ctx.Err(); err != nil {
		return fileops.Result{}, err
	}
	if err := read(f, offset, out); err != nil {
		return fileops.Result{}, err
	}
	if err := f.Sync(); err != nil {
		return fileops.Result{}, err
	}
	info, err := f.Stat()
	if err != nil {
		return fileops.Result{}, err
	}
	if info.Size() != size {
		return fileops.Result{}, io.ErrUnexpectedEOF
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return fileops.Result{}, err
	}
	return fileops.ReceiveFile(ctx, target, path.Base(source), func(dest *os.File) error {
		_, err := io.Copy(dest, f)
		return err
	})
}

func openPartial(name string) (*os.File, error) {
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fileops.ErrSourceChanged
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		f.Close()
		return nil, fileops.ErrSourceChanged
	}
	return f, nil
}

func (s *Session) downloadPartial(ctx context.Context, source, target string, info os.FileInfo) (fileops.Result, error) {
	version := fmt.Sprintf("%d/%d", info.Size(), info.ModTime().UnixNano())
	return receivePartial(ctx, source, target, version, info.Size(), func(part *os.File, offset int64, out io.Writer) error {
		input, err := s.client.Open(source)
		if err != nil {
			return err
		}
		defer input.Close()
		if offset > 0 {
			if err = sameBoundary(part, input, offset); err != nil {
				return err
			}
			if _, err = input.Seek(offset, io.SeekStart); err != nil {
				return err
			}
		}
		if _, err = io.Copy(out, input); err != nil {
			return err
		}
		current, err := s.client.Lstat(source)
		if err != nil {
			return err
		}
		if !current.Mode().IsRegular() || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
			return fileops.ErrSourceChanged
		}
		return nil
	})
}

type rcloneVersion struct {
	Size    int64
	ModTime string
	ID      string
	IsDir   bool
}

func (s *rcloneSession) version(ctx context.Context, source string) (rcloneVersion, error) {
	var v rcloneVersion
	data, err := rcloneOutput(s.command(ctx, "lsjson", []string{"--stat", "--no-mimetype"}, source), 64<<10)
	if err != nil {
		return v, err
	}
	err = json.Unmarshal(data, &v)
	return v, err
}

func (s *rcloneSession) downloadPartial(ctx context.Context, source, target string, v rcloneVersion) (fileops.Result, error) {
	data, _ := json.Marshal(v)
	return receivePartial(ctx, source, target, string(data), v.Size, func(part *os.File, offset int64, out io.Writer) error {
		var opts []string
		if offset > 0 {
			n := min(offset, 32<<10)
			sample, err := rcloneOutput(s.command(ctx, "cat", []string{"--offset", strconv.FormatInt(offset-n, 10), "--count", strconv.FormatInt(n, 10)}, source), n)
			if err != nil {
				return err
			}
			if err = sameBoundary(io.NewSectionReader(part, offset-n, n), bytes.NewReader(sample), n); err != nil {
				return err
			}
			opts = []string{"--offset", strconv.FormatInt(offset, 10)}
		}
		cmd := s.command(ctx, "cat", opts, source)
		cmd.Stdout = out
		if err := cmd.Run(); err != nil {
			return err
		}
		after, err := s.version(ctx, source)
		if err != nil {
			return err
		}
		if after != v {
			return fileops.ErrSourceChanged
		}
		return nil
	})
}
