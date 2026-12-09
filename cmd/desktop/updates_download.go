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
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSHandshakeTimeout = 25 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	client.Transport = transport
	return &client
}()

func downloadReleaseAsset(ctx context.Context, client *http.Client, update releaseUpdate, path string) error {
	if update.size <= 0 || update.size > maxUpdateBytes {
		return errors.New("更新包大小与发布记录不符。")
	}
	const attempts = 3
	for attempt := 1; ; attempt++ {
		// Start each request at the release URL so GitHub issues a new asset redirect.
		attemptCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		retry, err := downloadReleaseAttempt(attemptCtx, client, update, path)
		cancel()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return updateDownloadInterrupted(ctx.Err())
		}
		if !retry || attempt == attempts {
			return err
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

func downloadReleaseAttempt(ctx context.Context, client *http.Client, update releaseUpdate, path string) (retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, update.DownloadURL, nil)
	if err != nil {
		return false, errors.New("更新包下载地址无效。")
	}
	req.Header.Set("User-Agent", "XFolder updater")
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
	if res.StatusCode != http.StatusOK {
		retry := res.StatusCode == http.StatusRequestTimeout || res.StatusCode == http.StatusTooManyRequests ||
			res.StatusCode >= 500 && res.StatusCode <= 599
		return retry, fmt.Errorf("更新下载服务返回 HTTP %d。可点击「下载安装包」通过浏览器下载。", res.StatusCode)
	}
	if res.ContentLength >= 0 && res.ContentLength != update.size {
		return false, errors.New("更新包大小与发布记录不符。")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, errors.New("无法创建更新包文件，请检查安装目录的写入权限。")
	}
	defer func() {
		if err != nil {
			_ = os.Remove(path)
		}
	}()
	sum := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(file, sum), io.LimitReader(res.Body, update.size+1))
	closeErr := file.Close()
	var diskError *os.PathError
	if closeErr != nil || errors.As(copyErr, &diskError) {
		return false, errors.New("无法保存更新包，请检查可用磁盘空间。")
	}
	if ctx.Err() != nil {
		return true, updateDownloadInterrupted(ctx.Err())
	}
	if copyErr != nil || n < update.size {
		return true, errors.New("更新下载中断。可点击「下载安装包」通过浏览器下载。")
	}
	if n != update.size || hex.EncodeToString(sum.Sum(nil)) != update.digest {
		return false, errors.New("更新包校验失败，当前应用已保留。")
	}
	return false, nil
}

func updateDownloadInterrupted(err error) error {
	if errors.Is(err, context.Canceled) {
		return errors.New("已取消更新。")
	}
	return errors.New("下载更新超时。可点击「下载安装包」通过浏览器下载。")
}
