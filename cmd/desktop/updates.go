package main

import (
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed VERSION
var versionFile string

const releasePage = "https://github.com/xrf64668/XFolder/releases"
const releaseAPI = "https://api.github.com/repos/xrf64668/XFolder/releases"
const latestReleaseEndpoint = releaseAPI + "/latest"
const maxUpdateBytes = 256 << 20

var releaseHTTPClient = &http.Client{
	Transport: newReleaseTransport(),
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || req.URL.Scheme != "https" {
			return errors.New("不接受此更新下载地址。")
		}
		switch req.URL.Host {
		case "api.github.com", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return nil
		default:
			return errors.New("不接受非 GitHub 的更新地址。")
		}
	},
}

func newReleaseTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = releaseProxy
	return transport
}

type releaseUpdate struct {
	LatestVersion    string `json:"latestVersion"`
	UpdateAvailable  bool   `json:"updateAvailable"`
	Notes            string `json:"notes"`
	ReleaseURL       string `json:"releaseURL"`
	DownloadURL      string `json:"downloadURL"`
	InstallAvailable bool   `json:"installAvailable"`
	assetAPIURL      string
	digest           string
	size             int64
}

type releaseProgress struct {
	Phase    string `json:"phase"`
	Received int64  `json:"received"`
	Total    int64  `json:"total"`
}

func (b *Browser) ApplicationVersion() string { return strings.TrimSpace(versionFile) }

func (b *Browser) CheckForUpdates() (releaseUpdate, error) {
	ctx, cancel := context.WithTimeout(b.ctx, 8*time.Second)
	defer cancel()
	update, err := checkRelease(ctx, latestReleaseEndpoint, b.ApplicationVersion(), runtime.GOOS, runtime.GOARCH)
	update.InstallAvailable = !b.secondary && runtime.GOOS == "darwin" && update.digest != ""
	return update, err
}

func (b *Browser) InstallUpdate(version string) error {
	if runtime.GOOS != "darwin" || b.secondary {
		return errors.New("请在 macOS 的主窗口中安装更新。")
	}
	update, err := b.CheckForUpdates()
	if err != nil {
		return err
	}
	if !update.InstallAvailable || update.LatestVersion != version {
		return errors.New("可安装版本已变化，请重新检查更新。")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return errors.New("请等当前文件操作完成后再安装更新。")
	}
	b.mu.Lock()
	if b.hasTransfersLocked("") {
		b.mu.Unlock()
		finish()
		return errors.New("请等传输完成后再安装更新。")
	}
	b.installing = true
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	report := func(progress releaseProgress) {
		wailsruntime.EventsEmit(b.ctx, "xfolder:update-progress", progress)
	}
	restart, err := installDesktopUpdate(ctx, b.ApplicationVersion(), update, report)
	b.mu.Lock()
	b.installing = false
	if err == nil {
		b.restartUpdate = restart
	}
	b.mu.Unlock()
	cancel()
	finish()
	if err != nil {
		return err
	}
	report(releaseProgress{Phase: "restarting"})
	wailsruntime.Quit(b.ctx)
	return nil
}

func checkRelease(ctx context.Context, endpoint, current, system, arch string) (releaseUpdate, error) {
	result := releaseUpdate{ReleaseURL: releasePage}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return result, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "XFolder/"+current)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := releaseHTTPClient.Do(req)
	if err != nil {
		return result, errors.New("无法连接 GitHub，请检查网络后重试。")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return result, nil
	case http.StatusTooManyRequests, http.StatusForbidden:
		return result, errors.New("GitHub 暂时限制了查询，请稍后再试。")
	default:
		return result, fmt.Errorf("GitHub 更新服务返回 HTTP %d。", res.StatusCode)
	}

	var release struct {
		Tag        string `json:"tag_name"`
		Body       string `json:"body"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			State  string `json:"state"`
			Digest string `json:"digest"`
			Size   int64  `json:"size"`
		} `json:"assets"`
	}
	const maxResponseBytes = 1 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes || json.Unmarshal(body, &release) != nil {
		return result, errors.New("GitHub 返回的版本信息无法读取。")
	}
	if release.Draft || release.Prerelease {
		return result, nil
	}
	latest, tagged := strings.CutPrefix(release.Tag, "v")
	next, valid := stableVersion(latest)
	installed, installedValid := stableVersion(current)
	if !tagged || !valid || !installedValid {
		return result, errors.New("无法识别版本号，无法比较新旧版本。")
	}
	result.LatestVersion = latest
	result.UpdateAvailable = slices.Compare(next[:], installed[:]) > 0
	result.Notes = strings.TrimSpace(release.Body)
	result.ReleaseURL = releasePage + "/tag/" + release.Tag
	if result.UpdateAvailable {
		name := installerName(release.Tag, system, arch)
		for _, asset := range release.Assets {
			if name != "" && asset.Name == name && asset.State == "uploaded" {
				result.DownloadURL = releasePage + "/download/" + release.Tag + "/" + name
				if asset.ID > 0 {
					result.assetAPIURL = fmt.Sprintf("%s/assets/%d", releaseAPI, asset.ID)
				}
				digest, tagged := strings.CutPrefix(asset.Digest, "sha256:")
				if _, err := hex.DecodeString(digest); tagged && len(digest) == 64 && err == nil && asset.Size > 0 && asset.Size <= maxUpdateBytes {
					result.digest, result.size = strings.ToLower(digest), asset.Size
				}
				break
			}
		}
	}
	return result, nil
}

func stableVersion(version string) ([3]uint32, bool) {
	var numbers [3]uint32
	parts := strings.Split(version, ".")
	if len(parts) != len(numbers) {
		return numbers, false
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return numbers, false
		}
		numbers[i] = uint32(n)
	}
	return numbers, true
}

func installerName(tag, system, arch string) string {
	if arch != "amd64" && arch != "arm64" {
		return ""
	}
	prefix := "XFolder-" + tag
	switch system {
	case "darwin":
		return prefix + "-macos-" + arch + ".dmg"
	case "windows":
		return prefix + "-windows-" + arch + "-setup.exe"
	case "linux":
		return prefix + "-linux-" + arch + ".deb"
	default:
		return ""
	}
}
