package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

var releaseDownloadClient = func() *http.Client {
	client := *releaseHTTPClient
	transport := newReleaseTransport()
	// Proxied HTTP/2 asset responses can stall mid-transfer. Keep TLS with HTTP/1.1 for installers.
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	transport.TLSHandshakeTimeout = 25 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	client.Transport = transport
	return &client
}()

func downloadReleaseAsset(ctx context.Context, client *http.Client, update releaseUpdate, path string) (err error) {
	if update.size <= 0 || update.size > maxUpdateBytes {
		return errors.New("更新包大小与发布记录不符。")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return errors.New("无法创建更新包文件，请检查安装目录的写入权限。")
	}
	defer func() {
		if closeErr := file.Close(); err == nil && closeErr != nil {
			err = errors.New("无法保存更新包，请检查可用磁盘空间。")
		}
		if err != nil {
			_ = os.Remove(path)
		}
	}()
	const attempts = 3
	for attempt := 1; ; attempt++ {
		// Start each request at the release URL so GitHub issues a new asset redirect.
		attemptCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		retry, transferErr := downloadReleaseAttempt(attemptCtx, client, update, file)
		cancel()
		if ctx.Err() != nil {
			return updateDownloadInterrupted(ctx.Err())
		}
		if transferErr == nil {
			return verifyReleaseDownload(file, update)
		}
		if !retry || attempt == attempts {
			return transferErr
		}
		timer := time.NewTimer(time.Duration(attempt) * time.Second)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return updateDownloadInterrupted(ctx.Err())
		}
	}
}

func downloadReleaseAttempt(ctx context.Context, client *http.Client, update releaseUpdate, file *os.File) (bool, error) {
	offset, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return false, errors.New("无法读取部分下载的更新包。")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, update.DownloadURL, nil)
	if err != nil {
		return false, errors.New("更新包下载地址无效。")
	}
	req.Header.Set("User-Agent", "XFolder updater")
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	res, err := client.Do(req)
	if err != nil {
		var networkError net.Error
		if errors.As(err, &networkError) && networkError.Timeout() {
			return true, updateDownloadInterrupted(context.DeadlineExceeded)
		}
		var connectionError *net.OpError
		return errors.As(err, &connectionError) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF),
			errors.New("无法连接更新下载服务。可点击「下载安装包」通过浏览器下载。")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		if offset > 0 {
			// A response without range support replaces the partial download.
			_, seekErr := file.Seek(0, io.SeekStart)
			if seekErr != nil || file.Truncate(0) != nil {
				return false, errors.New("无法重新写入更新包。")
			}
			offset = 0
		}
	case http.StatusPartialContent:
		wantRange := fmt.Sprintf("bytes %d-%d/%d", offset, update.size-1, update.size)
		if offset == 0 || res.Header.Get("Content-Range") != wantRange {
			return false, errors.New("更新包的续传范围与发布记录不符。")
		}
	default:
		retry := res.StatusCode == http.StatusRequestTimeout || res.StatusCode == http.StatusTooManyRequests ||
			res.StatusCode >= 500 && res.StatusCode <= 599
		return retry, fmt.Errorf("更新下载服务返回 HTTP %d。可点击「下载安装包」通过浏览器下载。", res.StatusCode)
	}
	remaining := update.size - offset
	if res.ContentLength >= 0 && res.ContentLength != remaining {
		return false, errors.New("更新包大小与发布记录不符。")
	}
	n, copyErr := io.Copy(file, io.LimitReader(res.Body, remaining+1))
	var diskError *os.PathError
	if errors.As(copyErr, &diskError) {
		return false, errors.New("无法保存更新包，请检查可用磁盘空间。")
	}
	if n > remaining {
		return false, errors.New("更新包大小与发布记录不符。")
	}
	if n == remaining {
		return false, nil
	}
	if ctx.Err() != nil {
		return true, updateDownloadInterrupted(ctx.Err())
	}
	return true, errors.New("更新下载中断。可点击「下载安装包」通过浏览器下载。")
}

func verifyReleaseDownload(file *os.File, update releaseUpdate) error {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return errors.New("无法读取已下载的更新包。")
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return errors.New("无法读取已下载的更新包。")
	}
	if hex.EncodeToString(sum.Sum(nil)) != update.digest {
		return errors.New("更新包校验失败，当前应用已保留。")
	}
	return nil
}

func updateDownloadInterrupted(err error) error {
	if errors.Is(err, context.Canceled) {
		return errors.New("已取消更新。")
	}
	return errors.New("下载更新超时。可点击「下载安装包」通过浏览器下载。")
}
