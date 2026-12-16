package main

/*
#cgo LDFLAGS: -framework AppKit -framework CFNetwork
#include <stdlib.h>
char *xfolderCopyUpdateProxy(const char *origin);
int xfolderOtherUpdateInstance(const char *bundle);
void xfolderShowUpdateError(const char *message);
char *xfolderRelaunchUpdatedApp(const char *bundle, const char *statePath);
*/
import "C"

import (
	"context"
	"debug/macho"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const macBundleID = "local.xfolder.app"
const macUpdateExecutable = "Contents/MacOS/XFolder"

func releaseProxy(req *http.Request) (*url.URL, error) {
	key := "HTTP_PROXY"
	if req.URL.Scheme == "https" {
		key = "HTTPS_PROXY"
	}
	if os.Getenv(key) != "" || os.Getenv(strings.ToLower(key)) != "" {
		return http.ProxyFromEnvironment(req)
	}
	// Static system proxies and bypass rules are resolved by origin, without the signed asset query.
	origin := C.CString(req.URL.Scheme + "://" + req.URL.Host)
	defer C.free(unsafe.Pointer(origin))
	proxy := C.xfolderCopyUpdateProxy(origin)
	if proxy == nil {
		return nil, nil
	}
	defer C.free(unsafe.Pointer(proxy))
	return url.Parse(C.GoString(proxy))
}

func installDesktopUpdate(ctx context.Context, current string, update releaseUpdate, report func(releaseProgress)) (func() error, error) {
	bundle, err := installedMacBundle()
	if err != nil {
		return nil, err
	}
	original, err := os.Stat(bundle)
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
	if err := downloadReleaseAsset(ctx, releaseDownloadClient, macSystemDownloadClient, update, image, report); err != nil {
		return nil, err
	}
	report(releaseProgress{Phase: "preparing"})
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
		err := startMacUpdateHelper(dir, original, bundle, staging, statePath, update.LatestVersion)
		if err != nil {
			_ = os.RemoveAll(staging)
			macUpdateAlert(err.Error())
		}
		return err
	}, nil
}

func installedMacBundle() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return "", err
	}
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	if filepath.Ext(bundle) != ".app" || executable != filepath.Join(bundle, macUpdateExecutable) {
		return "", errors.New("请从已安装的 XFolder.app 中更新。")
	}
	return bundle, nil
}

// Run the final swap outside the GUI process so Launch Services can reopen
// the installed app normally after the previous Dock owner has exited.
func startMacUpdateHelper(dir *os.File, original os.FileInfo, bundle, staging, statePath, version string) error {
	installed, err := os.Open(bundle)
	if err != nil {
		return err
	}
	defer installed.Close()
	if info, err := installed.Stat(); err != nil || !os.SameFile(original, info) {
		return errors.New("安装位置已变化，请重新打开 XFolder 后检查更新。")
	}
	stage, err := os.Open(staging)
	if err != nil {
		return err
	}
	defer stage.Close()
	// Run the same signed executable outside the .app so Launch Services
	// does not see the updater itself as the instance it should activate.
	helper := macUpdateHelperPath(bundle, staging)
	cmd := exec.Command(helper, "--finish-mac-update",
		strconv.Itoa(os.Getpid()), filepath.Base(staging), statePath, version, bundle)
	cmd.ExtraFiles = []*os.File{dir, installed, stage}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func macUpdateHelperPath(bundle, staging string) string {
	installed := filepath.Join(bundle, macUpdateExecutable)
	helper := filepath.Join(staging, "xfolder-update")
	if err := os.Link(installed, helper); err != nil {
		// Keep updates available on volumes without hard links.
		return installed
	}
	return helper
}

func finishMacUpdate(args []string) (err error) {
	if len(args) != 5 || !filepath.IsAbs(args[4]) || filepath.Ext(args[4]) != ".app" ||
		filepath.Base(args[1]) != args[1] || !strings.HasPrefix(args[1], ".xfolder-update-") {
		return errors.New("无效的更新请求。")
	}
	parent, err := strconv.Atoi(args[0])
	if err != nil || parent <= 1 {
		return errors.New("无效的更新进程。")
	}
	bundle := args[4]
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	helper, err := os.Stat(executable)
	if err != nil {
		return err
	}
	binary, err := os.Lstat(filepath.Join(bundle, macUpdateExecutable))
	if err != nil || !binary.Mode().IsRegular() || !os.SameFile(helper, binary) {
		return errors.New("更新助手与当前应用不匹配。")
	}
	// Match the handles handed off by startMacUpdateHelper, even if the
	// paths have been renamed while the old process was shutting down.
	dir := os.NewFile(3, "install directory")
	installed := os.NewFile(4, "installed bundle")
	stage := os.NewFile(5, "staging directory")
	for _, file := range []*os.File{dir, installed, stage} {
		unix.CloseOnExec(int(file.Fd()))
	}
	defer dir.Close()
	defer installed.Close()
	defer stage.Close()
	locked, err := dir.Stat()
	if err != nil {
		return err
	}
	root, err := os.Stat(filepath.Dir(bundle))
	if err != nil || !os.SameFile(root, locked) || unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return errors.New("无法接管更新锁。")
	}
	original, err := installed.Stat()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			macUpdateAlert(err.Error())
		}
	}()
	staging := filepath.Join(filepath.Dir(bundle), args[1])
	expected, err := stage.Stat()
	if err != nil {
		return err
	}
	info, err := os.Lstat(staging)
	if err != nil || !info.IsDir() || !os.SameFile(info, expected) {
		return errors.New("更新目录不可用。")
	}
	preserve := false
	defer func() {
		if now, err := os.Lstat(staging); !preserve && err == nil && os.SameFile(now, expected) {
			_ = os.RemoveAll(staging)
		}
	}()
	candidate := filepath.Join(staging, "XFolder.app")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for os.Getppid() == parent {
		select {
		case <-ctx.Done():
			return errors.New("旧版本未退出，请重新打开 XFolder。")
		case <-time.After(50 * time.Millisecond):
		}
	}
	requirement, err := macUpdateRequirement(ctx, bundle)
	if err != nil {
		return err
	}
	if err := verifyMacUpdateBundle(ctx, candidate, args[3], requirement); err != nil {
		return err
	}
	preserve, err = replaceMacUpdate(bundle, candidate, args[2], original)
	return err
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

func relaunchMacUpdate(bundle, statePath string) error {
	path := C.CString(bundle)
	defer C.free(unsafe.Pointer(path))
	state := C.CString(statePath)
	defer C.free(unsafe.Pointer(state))
	failure := C.xfolderRelaunchUpdatedApp(path, state)
	if failure == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(failure))
	return errors.New(C.GoString(failure))
}

func replaceMacUpdate(bundle, candidate, statePath string, original os.FileInfo) (preserveBackup bool, err error) {
	relaunch := func() error { return relaunchMacUpdate(bundle, statePath) }
	info, err := os.Lstat(bundle)
	if err != nil || !os.SameFile(info, original) {
		return false, errors.New("安装位置已变化，请重新打开 XFolder 后检查更新。")
	}
	if macOtherUpdateInstance(bundle) {
		return false, errors.New("请关闭其他 XFolder 窗口后重试。")
	}
	return publishMacUpdate(bundle, candidate, relaunch)
}

func publishMacUpdate(bundle, candidate string, relaunch func() error) (bool, error) {
	// After verification keep the rollback copy out of Launch Services'
	// application search while the updated bundle is being opened.
	payload := filepath.Join(filepath.Dir(candidate), "payload")
	if err := unix.RenamexNp(candidate, payload, unix.RENAME_EXCL); err != nil {
		return false, errors.Join(err, relaunch())
	}
	return swapMacContents(bundle, payload, relaunch)
}

// Keep the directory bookmarked by the Dock. All signed files live together
// in Contents, so both replacement and rollback are still atomic.
func swapMacContents(bundle, candidate string, relaunch func() error) (bool, error) {
	current := filepath.Join(bundle, "Contents")
	next := filepath.Join(candidate, "Contents")
	for _, path := range []string{candidate, current, next} {
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			return false, errors.New("应用目录已变化，已停止更新。")
		}
	}
	swap := func() error {
		return unix.RenamexNp(current, next, unix.RENAME_SWAP)
	}
	if err := swap(); err != nil {
		return false, errors.Join(fmt.Errorf("无法替换应用：%w", err), relaunch())
	}
	if err := relaunch(); err != nil {
		if rollbackErr := swap(); rollbackErr != nil {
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
