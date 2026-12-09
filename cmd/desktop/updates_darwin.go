package main

/*
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
int xfolderOtherUpdateInstance(const char *bundle);
void xfolderShowUpdateError(const char *message);
*/
import "C"

import (
	"context"
	"crypto/sha256"
	"debug/macho"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const macBundleID = "local.xfolder.app"
const macUpdateExecutable = "Contents/MacOS/XFolder"

func installDesktopUpdate(ctx context.Context, current string, update releaseUpdate) (func() error, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return nil, err
	}
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	if filepath.Ext(bundle) != ".app" || executable != filepath.Join(bundle, macUpdateExecutable) {
		return nil, errors.New("请从已安装的 XFolder.app 中更新。")
	}
	info, err := os.Stat(bundle)
	if err != nil {
		return nil, err
	}
	if macOtherUpdateInstance(bundle) {
		return nil, errors.New("请关闭其他 XFolder 窗口后重试。")
	}
	requirement, err := macUpdateRequirement(ctx, bundle)
	if err != nil {
		return nil, err
	}
	if err := verifyMacUpdateBundle(ctx, bundle, current, requirement); err != nil {
		return nil, fmt.Errorf("当前应用无法原地更新，请使用安装包：%w", err)
	}
	dir, err := os.Open(filepath.Dir(bundle))
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		dir.Close()
		return nil, errors.New("另一个更新正在进行，或当前安装目录不支持更新。")
	}
	staging, err := os.MkdirTemp(filepath.Dir(bundle), ".xfolder-update-")
	if err != nil {
		dir.Close()
		return nil, errors.New("无法写入当前安装目录。请将 XFolder 复制到可写的应用程序目录后重试。")
	}
	prepareOK := false
	defer func() {
		if !prepareOK {
			dir.Close()
			_ = os.RemoveAll(staging)
		}
	}()
	image := filepath.Join(staging, "update.dmg")
	if err := downloadMacUpdate(ctx, update, image); err != nil {
		return nil, err
	}
	candidate := filepath.Join(staging, "XFolder.app")
	if err := stageMacUpdate(ctx, image, candidate); err != nil {
		return nil, err
	}
	if err := verifyMacUpdateBundle(ctx, candidate, update.LatestVersion, requirement); err != nil {
		return nil, err
	}
	if macOtherUpdateInstance(bundle) {
		return nil, errors.New("请关闭其他 XFolder 窗口后重试。")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	statePath := os.Getenv("XFOLDER_STATE_PATH")
	if len(os.Args) > 2 && os.Args[1] == "--state" {
		statePath = os.Args[2]
	}
	if statePath != "" {
		statePath, err = filepath.Abs(statePath)
		if err != nil {
			return nil, err
		}
	}
	prepareOK = true
	return func() error {
		defer dir.Close()
		preserveBackup, err := replaceMacUpdate(bundle, candidate, statePath, info)
		if !preserveBackup {
			_ = os.RemoveAll(staging)
		}
		if err != nil {
			macUpdateAlert(err.Error())
		}
		return err
	}, nil
}

func downloadMacUpdate(ctx context.Context, update releaseUpdate, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, update.DownloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "XFolder updater")
	res, err := releaseHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("下载更新失败：%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("下载更新失败（HTTP %d）。", res.StatusCode)
	}
	if update.size <= 0 || update.size > maxUpdateBytes || res.ContentLength >= 0 && res.ContentLength != update.size {
		return errors.New("更新包大小与发布记录不符。")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, sum), io.LimitReader(res.Body, update.size+1))
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if n != update.size || hex.EncodeToString(sum.Sum(nil)) != update.digest {
		return errors.New("更新包校验失败，未替换应用。")
	}
	return nil
}

func stageMacUpdate(ctx context.Context, image, candidate string) (err error) {
	mount := filepath.Join(filepath.Dir(candidate), "mount")
	if err := os.Mkdir(mount, 0700); err != nil {
		return err
	}
	if _, err := runMacUpdateTool(ctx, "/usr/bin/hdiutil", "attach", "-readonly", "-nobrowse", "-noautoopen", "-mountpoint", mount, image); err != nil {
		return err
	}
	defer func() {
		detachCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, detachErr := runMacUpdateTool(detachCtx, "/usr/bin/hdiutil", "detach", mount)
		err = errors.Join(err, detachErr)
	}()
	source := filepath.Join(mount, "XFolder.app")
	info, err := os.Lstat(source)
	if err != nil || !info.IsDir() {
		return errors.New("磁盘映像内缺少 XFolder.app。")
	}
	_, err = runMacUpdateTool(ctx, "/usr/bin/ditto", source, candidate)
	return err
}

func macUpdateRequirement(ctx context.Context, bundle string) (string, error) {
	requirement := `identifier "` + macBundleID + `"`
	details, err := runMacUpdateTool(ctx, "/usr/bin/codesign", "-dv", "--verbose=4", bundle)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(details, "\n") {
		team, ok := strings.CutPrefix(line, "TeamIdentifier=")
		if !ok {
			continue
		}
		if team == "not set" {
			return requirement, nil
		}
		if len(team) != 10 || strings.ContainsFunc(team, func(r rune) bool {
			return !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
		}) {
			return "", errors.New("无法验证当前应用的签名团队。")
		}
		return requirement + ` and anchor apple generic and certificate leaf[subject.OU] = "` + team + `"`, nil
	}
	return "", errors.New("无法读取当前应用的签名。")
}

func verifyMacUpdateBundle(ctx context.Context, bundle, version, requirement string) error {
	plist := filepath.Join(bundle, "Contents/Info.plist")
	for key, want := range map[string]string{
		"CFBundleIdentifier": macBundleID, "CFBundleExecutable": "XFolder", "CFBundleShortVersionString": version,
	} {
		value, err := runMacUpdateTool(ctx, "/usr/libexec/PlistBuddy", "-c", "Print :"+key, plist)
		if err != nil || strings.TrimSpace(value) != want {
			return fmt.Errorf("应用包的 %s 与发布信息不符。", key)
		}
	}
	file, err := macho.Open(filepath.Join(bundle, macUpdateExecutable))
	if err != nil {
		return fmt.Errorf("无法读取应用程序：%w", err)
	}
	defer file.Close()
	if file.Cpu != map[string]macho.Cpu{"arm64": macho.CpuArm64, "amd64": macho.CpuAmd64}[runtime.GOARCH] {
		return errors.New("安装包的处理器架构与当前版本不符。")
	}
	_, err = runMacUpdateTool(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", "-R", "="+requirement, bundle)
	return err
}

func replaceMacUpdate(bundle, candidate, statePath string, original os.FileInfo) (preserveBackup bool, err error) {
	relaunch := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		args := []string{"-n", "-a", bundle}
		if statePath != "" {
			args = append(args, "--args", "--state", statePath)
		}
		_, err := runMacUpdateTool(ctx, "/usr/bin/open", args...)
		return err
	}
	info, err := os.Lstat(bundle)
	if err != nil || !os.SameFile(info, original) {
		return false, errors.New("安装位置已变化，请重新打开 XFolder 后检查更新。")
	}
	if macOtherUpdateInstance(bundle) {
		return false, errors.New("请关闭其他 XFolder 窗口后重试。")
	}
	if err := unix.RenamexNp(bundle, candidate, unix.RENAME_SWAP); err != nil {
		return false, errors.Join(fmt.Errorf("无法替换应用：%w", err), relaunch())
	}
	if err := relaunch(); err != nil {
		if rollbackErr := unix.RenamexNp(bundle, candidate, unix.RENAME_SWAP); rollbackErr != nil {
			return true, errors.Join(err, fmt.Errorf("旧版本保留在 %s：%w", candidate, rollbackErr))
		}
		return false, errors.Join(fmt.Errorf("新版本无法启动，已恢复旧版本：%w", err), relaunch())
	}
	return false, nil
}

func macOtherUpdateInstance(bundle string) bool {
	path := C.CString(bundle)
	defer C.free(unsafe.Pointer(path))
	return C.xfolderOtherUpdateInstance(path) != 0
}

func runMacUpdateTool(ctx context.Context, path string, args ...string) (string, error) {
	data, err := exec.CommandContext(ctx, path, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s：%s (%w)", filepath.Base(path), strings.TrimSpace(string(data)), err)
	}
	return string(data), nil
}

func macUpdateAlert(message string) {
	value := C.CString(message)
	defer C.free(unsafe.Pointer(value))
	C.xfolderShowUpdateError(value)
}
