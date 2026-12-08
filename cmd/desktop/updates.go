package main

import (
	"context"
	_ "embed"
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
)

//go:embed VERSION
var versionFile string

const releasePage = "https://github.com/xrf64668/XFolder/releases"
const latestReleaseEndpoint = "https://api.github.com/repos/xrf64668/XFolder/releases/latest"

type releaseUpdate struct {
	LatestVersion   string `json:"latestVersion"`
	UpdateAvailable bool   `json:"updateAvailable"`
	Notes           string `json:"notes"`
	ReleaseURL      string `json:"releaseURL"`
	DownloadURL     string `json:"downloadURL"`
}

func (b *Browser) ApplicationVersion() string { return strings.TrimSpace(versionFile) }

func (b *Browser) CheckForUpdates() (releaseUpdate, error) {
	ctx, cancel := context.WithTimeout(b.ctx, 8*time.Second)
	defer cancel()
	return checkRelease(ctx, latestReleaseEndpoint, b.ApplicationVersion(), runtime.GOOS, runtime.GOARCH)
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
	res, err := http.DefaultClient.Do(req)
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
			Name  string `json:"name"`
			State string `json:"state"`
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
