package remote

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"

	"xfolder/internal/fileops"
)

// CheckFolder rejects aliases before traversing an SFTP tree, including when
// a parent was replaced by a symlink while a task was offline.
func CheckFolder(ctx context.Context, s FileSession, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ssh, ok := s.(*Session); ok {
		info, err := ssh.client.Lstat(name)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s: %w", name, fileops.ErrSourceChanged)
		}
	}
	return nil
}

// Create one level at a time. Reusing a real directory is necessary after
// losing an acknowledgement or when merging two trees. Files stay exclusive.
func EnsureFolder(ctx context.Context, s FileSession, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if provider, ok := s.(interface {
		EnsureFolder(context.Context, string) error
	}); ok {
		return provider.EnsureFolder(ctx, name)
	}
	return errors.New("此服务器不支持创建文件夹")
}

func (s *Session) EnsureFolder(ctx context.Context, name string) error {
	if err := CheckFolder(ctx, s, name); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := s.client.Mkdir(name); err != nil {
		if check := CheckFolder(ctx, s, name); check != nil {
			return err
		}
	}
	return nil
}

func (s *webdavSession) EnsureFolder(ctx context.Context, name string) error {
	res, err := s.send(ctx, "MKCOL", name, nil, nil, 0)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode == http.StatusCreated {
		return nil
	}
	if res.StatusCode == http.StatusMethodNotAllowed || res.StatusCode == http.StatusConflict {
		props, err := s.properties(ctx, name, "0")
		if err != nil {
			return err
		}
		if props[name].Resource.Collection != nil {
			return nil
		}
		return os.ErrExist
	}
	return davError(res.StatusCode, "create folder")
}

func (s *rcloneSession) EnsureFolder(ctx context.Context, name string) error {
	return s.command(ctx, "mkdir", nil, name).Run()
}
