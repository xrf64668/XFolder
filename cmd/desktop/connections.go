package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"xfolder/internal/fileops"
	"xfolder/internal/remote"
)

func (b *Browser) ServerProfiles(action, previous string, profile remote.Profile) ([]remote.Profile, error) {
	switch action {
	case "save":
		return b.SaveServerProfile(previous, profile, profile.Credential != "", "")
	case "remove":
		b.settingsMu.Lock()
		defer b.settingsMu.Unlock()
		old, err := b.savedServerProfile(previous)
		if err != nil {
			return nil, err
		}
		profiles, err := b.workspace.UpdateServerProfiles(action, previous, profile, old)
		if err != nil {
			return nil, err
		}
		b.supersedeServerStartup()
		return profiles, forgetServerCredential(old)
	}
	return b.workspace.ServerProfiles(action, previous, profile)
}

func (b *Browser) SFTPHostFingerprint(host string, port int) (string, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return "", err
	}
	defer finish()
	return remote.SFTPHostFingerprint(ctx, host, port)
}

func (b *Browser) ConnectServer(profile remote.Profile, secret string) (remote.Directory, error) {
	key, err := remote.NormalizePublicKey(profile.PublicKey)
	if err != nil {
		return remote.Directory{}, err
	}
	profile.PublicKey = key
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return remote.Directory{}, err
	}
	defer finish()
	generation := b.supersedeServerStartup()
	return b.connectServer(ctx, profile, secret, generation)
}

type startupServerView struct {
	Name      string           `json:"name"`
	Directory remote.Directory `json:"directory"`
}

func (b *Browser) ConnectStartupServer() (startupServerView, error) {
	if b.secondary {
		return startupServerView{}, nil
	}
	profiles, err := b.workspace.ServerProfiles("list", "", remote.Profile{})
	if err != nil {
		return startupServerView{}, err
	}
	for _, profile := range profiles {
		if !profile.AutoStartup || !profile.CanConnectUnattended() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		b.mu.Lock()
		if b.remoteGeneration != 0 {
			b.mu.Unlock()
			return startupServerView{}, nil
		}
		b.remoteGeneration++
		generation := b.remoteGeneration
		b.remoteStartup = cancel
		b.mu.Unlock()
		directory, err := b.connectServer(ctx, profile, "", generation)
		b.mu.Lock()
		superseded := b.remoteGeneration != generation
		if !superseded {
			b.remoteStartup = nil
		}
		b.mu.Unlock()
		if superseded {
			return startupServerView{}, nil
		}
		return startupServerView{Name: profile.Name, Directory: directory}, err
	}
	return startupServerView{}, nil
}

func (b *Browser) ConnectSavedServer(expected remote.Profile) (remote.Directory, error) {
	profiles, err := b.workspace.ServerProfiles("list", "", remote.Profile{})
	if err != nil {
		return remote.Directory{}, err
	}
	for _, profile := range profiles {
		if profile == expected && profile.OnDemand && profile.CanConnectUnattended() {
			return b.ConnectServer(profile, "")
		}
	}
	return remote.Directory{}, errors.New("automatic connection is unavailable for this saved profile")
}

func (b *Browser) supersedeServerStartup() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.remoteGeneration++
	if b.remoteStartup != nil {
		b.remoteStartup()
		b.remoteStartup = nil
	}
	return b.remoteGeneration
}

func (b *Browser) connectServer(ctx context.Context, profile remote.Profile, secret string, generation uint64) (remote.Directory, error) {
	if err := ctx.Err(); err != nil {
		return remote.Directory{}, err
	}
	secret, err := b.serverSecret(profile, secret)
	if err != nil {
		return remote.Directory{}, err
	}
	if err := ctx.Err(); err != nil {
		return remote.Directory{}, err
	}
	session, err := remote.ConnectFiles(ctx, profile, secret)
	if err != nil {
		return remote.Directory{}, err
	}
	directory, err := session.List(ctx, profile.Start)
	if err != nil {
		_ = session.Close()
		return remote.Directory{}, err
	}
	b.mu.Lock()
	if b.remoteGeneration != generation || ctx.Err() != nil {
		b.mu.Unlock()
		_ = session.Close()
		return remote.Directory{}, context.Canceled
	}
	previous := b.remote
	b.remote = session
	b.remoteText, b.remoteTextToken = nil, ""
	b.mu.Unlock()
	if previous != nil {
		_ = previous.Close()
	}
	return directory, nil
}

func (b *Browser) DisconnectServer() {
	b.mu.Lock()
	b.remoteGeneration++
	if b.remoteStartup != nil {
		b.remoteStartup()
		b.remoteStartup = nil
	}
	session := b.remote
	b.remote = nil
	b.remoteText, b.remoteTextToken = nil, ""
	b.mu.Unlock()
	if session != nil {
		_ = session.Close()
	}
}

func (b *Browser) activeServer() (remote.FileSession, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.remote == nil {
		return nil, errors.New("connect a server first")
	}
	return b.remote, nil
}

func (b *Browser) ListServer(directory string) (remote.Directory, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return remote.Directory{}, err
	}
	defer finish()
	session, err := b.activeServer()
	if err != nil {
		return remote.Directory{}, err
	}
	return session.List(ctx, directory)
}

func (b *Browser) PreviewServerText(directory, name string) (textPreview, error) {
	if !path.IsAbs(directory) || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return textPreview{}, errors.New("invalid remote file path")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return textPreview{}, err
	}
	defer finish()
	session, err := b.activeServer()
	if err != nil {
		return textPreview{}, err
	}
	bytes, err := session.ReadPrefix(ctx, path.Join(directory, name), textPreviewLimit+1)
	if err != nil {
		return textPreview{}, err
	}
	return makeTextPreview(bytes), nil
}

func (b *Browser) CreateServerPublicLink(directory, name string) (string, error) {
	if !path.IsAbs(directory) || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", errors.New("invalid remote file path")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return "", err
	}
	defer finish()
	session, err := b.activeServer()
	if err != nil {
		return "", err
	}
	return remote.PublicLink(ctx, session, path.Join(directory, name))
}

type serverTextDraft struct {
	Token string `json:"token"`
	Text  string `json:"text"`
}

func (b *Browser) OpenServerTextEditor(directory, name string) (serverTextDraft, error) {
	if !path.IsAbs(directory) || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return serverTextDraft{}, errors.New("invalid remote file path")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return serverTextDraft{}, err
	}
	defer finish()
	session, err := b.activeServer()
	if err != nil {
		return serverTextDraft{}, err
	}
	edit, source, err := remote.BeginTextEdit(ctx, session, path.Join(directory, name))
	if err != nil {
		return serverTextDraft{}, err
	}
	token := rand.Text()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.remote != session || ctx.Err() != nil {
		return serverTextDraft{}, errors.New("the active connection has changed")
	}
	b.remoteText, b.remoteTextToken = edit, token
	return serverTextDraft{Token: token, Text: source}, nil
}

func (b *Browser) DiscardServerTextEditor(token string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if token == b.remoteTextToken {
		b.remoteText, b.remoteTextToken = nil, ""
	}
}

func (b *Browser) SaveServerTextEditor(token, content string) error {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return err
	}
	defer finish()
	b.mu.Lock()
	edit, session, currentToken := b.remoteText, b.remote, b.remoteTextToken
	b.mu.Unlock()
	if edit == nil || token == "" || token != currentToken {
		return errors.New("open the remote editor again before saving")
	}
	if err := edit.Save(ctx, session, content); err != nil {
		return err
	}
	b.DiscardServerTextEditor(token)
	return nil
}

func (b *Browser) DownloadServer(directory, name string, pane int, revision uint64) (fileops.Result, error) {
	return b.DownloadServerToPane(directory, name, pane, revision, false)
}

func (b *Browser) DownloadServerToPane(directory, name string, pane int, revision uint64, move bool) (fileops.Result, error) {
	if !path.IsAbs(directory) || path.Base(name) != name || name == "." || name == ".." || strings.ContainsRune(name, 0) {
		return fileops.Result{}, errors.New("invalid remote file path")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return fileops.Result{}, err
	}
	defer finish()
	target, err := b.workspace.PanePath(pane, revision)
	if err != nil {
		return fileops.Result{}, err
	}
	session, err := b.activeServer()
	if err != nil {
		return fileops.Result{}, err
	}
	if move && !remote.CanMove(session) {
		return fileops.Result{}, errors.New("this server does not support moving the original to recovery")
	}
	source := path.Join(directory, name)
	result, err := remote.DownloadFile(ctx, session, source, target,
		filepath.Join(b.workspace.StateDirectory(), "server-downloads"))
	if err == nil && move {
		result.RecoveryPath, err = remote.RetainRemoteFile(ctx, session, source)
	}
	return result, err
}

func (b *Browser) UploadServer(directory string, pane int, revision uint64, row int) (string, error) {
	return b.UploadPaneToServer(directory, pane, revision, row, false)
}

func (b *Browser) UploadPaneToServer(directory string, pane int, revision uint64, row int, move bool) (string, error) {
	if !path.IsAbs(directory) {
		return "", errors.New("remote destination must be absolute")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return "", err
	}
	defer finish()
	source, info, err := b.workspace.SelectedPath(pane, revision, row)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("only regular files can be uploaded")
	}
	session, err := b.activeServer()
	if err != nil {
		return "", err
	}
	destination := path.Join(directory, filepath.Base(source))
	location, err := remote.UploadFile(ctx, session, fileops.LocalItem{Path: source, Info: info}, destination)
	if err != nil || !move {
		return location, err
	}
	stored, err := fileops.Run(ctx, fileops.Request{Action: fileops.Remove, SourceDir: filepath.Dir(source),
		Name: filepath.Base(source), SourceInfo: info})
	if stored.RecoveryPath != "" {
		err = errors.Join(err, b.workspace.RecordRecoveries([]string{stored.RecoveryPath}))
	}
	if err != nil {
		return location, fmt.Errorf("已复制至 %s，本地原件处理失败：%w", location, err)
	}
	return location, nil
}

func (b *Browser) OpenRcloneConfiguration(config, executable string) error {
	if !filepath.IsAbs(config) || strings.ContainsRune(config, 0) {
		return errors.New("choose an absolute path for the rclone configuration file")
	}
	executable, err := remote.RcloneProgram(executable)
	if err != nil {
		return err
	}
	return startInteractive(filepath.Dir(config), executable, "--config", config, "config")
}

func (b *Browser) CopyBetweenServers(directory, name string, profile remote.Profile, targetDir, targetSecret string) (string, error) {
	return b.TransferBetweenServers(directory, name, profile, targetDir, targetSecret, false)
}

func (b *Browser) TransferBetweenServers(directory, name string, profile remote.Profile, targetDir, targetSecret string, move bool) (string, error) {
	if !path.IsAbs(directory) || path.Base(name) != name || name == "/" || name == "." || name == ".." || strings.ContainsAny(name, "\\\x00") || !path.IsAbs(targetDir) {
		return "", errors.New("choose a regular remote file and an absolute destination folder")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return "", err
	}
	defer finish()
	source, err := b.activeServer()
	if err != nil {
		return "", err
	}
	if move && !remote.CanMove(source) {
		return "", errors.New("this server does not support moving the original to recovery")
	}
	staging, err := b.workspace.ServerCopyDirectory(profile)
	if err != nil {
		return "", err
	}
	targetSecret, err = b.serverSecret(profile, targetSecret)
	if err != nil {
		return "", err
	}
	target, err := remote.ConnectFiles(ctx, profile, targetSecret)
	if err != nil {
		return "", err
	}
	defer target.Close()
	file := path.Join(directory, name)
	location, err := remote.CopyFile(ctx, source, target, file, targetDir, staging)
	if err != nil || !move {
		return location, err
	}
	recovery, err := remote.RetainRemoteFile(ctx, source, file)
	if err != nil {
		return location, fmt.Errorf("已复制至 %s：%w", location, err)
	}
	return fmt.Sprintf("%s（原件保留在 %s）", location, recovery), nil
}

func (b *Browser) MoveServerFile(directory, name, targetDir string) (string, error) {
	if !path.IsAbs(directory) || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", errors.New("invalid remote source")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return "", err
	}
	defer finish()
	session, err := b.activeServer()
	if err != nil {
		return "", err
	}
	return remote.MoveWithin(ctx, session, path.Join(directory, name), targetDir)
}

func (b *Browser) OpenNetworkShare(address string) error {
	return openNetworkShare(address, false)
}

func (b *Browser) MountNetworkShare(address string) error {
	return openNetworkShare(address, true)
}

func openNetworkShare(address string, mount bool) error {
	uri, err := url.Parse(strings.TrimSpace(address))
	if err != nil || uri.Hostname() == "" || uri.User != nil || uri.RawQuery != "" || uri.Fragment != "" {
		return errors.New("use a share URL with a host and without embedded credentials")
	}
	switch uri.Scheme {
	case "smb", "afp", "nfs":
	default:
		return errors.New("supported system share schemes are smb, afp and nfs")
	}
	switch runtime.GOOS {
	case "darwin":
		if uri.Scheme == "afp" {
			version, err := exec.Command("/usr/bin/sw_vers", "-productVersion").Output()
			if err == nil {
				majorVersion, _, _ := strings.Cut(strings.TrimSpace(string(version)), ".")
				if major, err := strconv.Atoi(majorVersion); err == nil && major >= 27 {
					return errors.New("macOS 27 及更新版本已停止支持 AFP。请使用 SMB 或 NFS 共享地址。")
				}
			}
		}
		return exec.Command("/usr/bin/open", "-b", "com.apple.finder", uri.String()).Run()
	case "windows":
		if uri.Scheme != "smb" || uri.Port() != "" || strings.ContainsAny(uri.Path, `\:`) {
			return errors.New("use an SMB share supported by Windows Explorer")
		}
		networkPath := `\\` + uri.Hostname() + filepath.FromSlash(uri.Path)
		if mount {
			return mountMappedShare(networkPath)
		}
		return openFile(networkPath)
	default:
		return exec.Command("gio", "open", uri.String()).Run()
	}
}
