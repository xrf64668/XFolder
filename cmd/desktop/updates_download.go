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
	"net/url"
	"os"
	"strings"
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
	transport.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, res *http.Response) error {
		if retryReleaseStatus(res.StatusCode) {
			return releaseProxyStatus(res.StatusCode)
		}
		return nil
	}
	client.Transport = transport
	return &client
}()

type releaseProxyStatus int

func (status releaseProxyStatus) Error() string { return fmt.Sprintf("update proxy HTTP %d", status) }

func retryReleaseStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500 && status <= 599
}

func downloadReleaseAsset(ctx context.Context, client, fallback *http.Client, update releaseUpdate, path string, report func(releaseProgress)) (err error) {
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
	report(releaseProgress{Phase: "connecting"})
	const attempts = 3
	for attempt := 1; ; attempt++ {
		// Start at an official release endpoint on each attempt to obtain a fresh asset redirect.
		assetAPI := update.assetAPIURL != "" && attempt%2 == 1
		attemptClient := client
		if attempt > 1 && fallback != nil {
			attemptClient = fallback
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		retry, transferErr := downloadReleaseAttempt(attemptCtx, attemptClient, update, file, assetAPI, report)
		cancel()
		if ctx.Err() != nil {
			return updateDownloadInterrupted(ctx.Err())
		}
		if transferErr == nil {
			report(releaseProgress{Phase: "verifying"})
			return verifyReleaseDownload(file, update)
		}
		if !retry || attempt == attempts {
			return transferErr
		}
		report(releaseProgress{Phase: "retrying"})
		timer := time.NewTimer(time.Duration(attempt) * time.Second)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return updateDownloadInterrupted(ctx.Err())
		}
	}
}

func downloadReleaseAttempt(ctx context.Context, client *http.Client, update releaseUpdate, file *os.File, assetAPI bool, report func(releaseProgress)) (bool, error) {
	offset, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return false, errors.New("无法读取部分下载的更新包。")
	}
	downloadURL := update.DownloadURL
	if assetAPI {
		downloadURL = update.assetAPIURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return false, errors.New("更新包下载地址无效。")
	}
	req.Header.Set("User-Agent", "XFolder updater")
	req.Header.Set("Accept-Encoding", "identity")
	if assetAPI {
		req.Header.Set("Accept", "application/octet-stream")
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	res, err := client.Do(req)
	if err != nil {
		var proxyStatus releaseProxyStatus
		if errors.As(err, &proxyStatus) {
			return true, errors.New("系统代理暂时无法连接更新服务。可点击「下载安装包」通过浏览器下载。")
		}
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
		if assetAPI && strings.Contains(res.Header.Get("Content-Type"), "json") {
			return true, errors.New("GitHub 更新接口暂时未返回安装包。")
		}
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
		retry := retryReleaseStatus(res.StatusCode) || assetAPI &&
			(res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusNotFound)
		return retry, fmt.Errorf("更新下载服务返回 HTTP %d。可点击「下载安装包」通过浏览器下载。", res.StatusCode)
	}
	remaining := update.size - offset
	if res.ContentLength >= 0 && res.ContentLength != remaining {
		return false, errors.New("更新包大小与发布记录不符。")
	}
	progress := releaseProgressWriter{Writer: file, report: report, received: offset, total: update.size}
	progress.emit()
	n, copyErr := io.Copy(&progress, io.LimitReader(res.Body, remaining+1))
	var diskError *os.PathError
	if errors.As(copyErr, &diskError) {
		return false, errors.New("无法保存更新包，请检查可用磁盘空间。")
	}
	if n > remaining {
		return false, errors.New("更新包大小与发布记录不符。")
	}
	if n > 0 && progress.received != progress.lastReceived {
		progress.emit()
	}
	if n == remaining {
		return false, nil
	}
	if ctx.Err() != nil {
		return true, updateDownloadInterrupted(ctx.Err())
	}
	return true, errors.New("更新下载中断。可点击「下载安装包」通过浏览器下载。")
}

type releaseProgressWriter struct {
	io.Writer
	report       func(releaseProgress)
	received     int64
	total        int64
	lastReceived int64
	lastReport   time.Time
}

func (w *releaseProgressWriter) Write(data []byte) (int, error) {
	n, err := w.Writer.Write(data)
	w.received += int64(n)
	if n > 0 && w.received < w.total && time.Since(w.lastReport) >= 250*time.Millisecond {
		w.emit()
	}
	return n, err
}

func (w *releaseProgressWriter) emit() {
	w.lastReport = time.Now()
	w.lastReceived = w.received
	w.report(releaseProgress{Phase: "downloading", Received: w.received, Total: w.total})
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
