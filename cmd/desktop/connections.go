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
	"slices"
	"strconv"
	"strings"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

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

func (b *Browser) ConnectServer(profile remote.Profile, secret string) (serverView, error) {
	key, err := remote.NormalizePublicKey(profile.PublicKey)
	if err != nil {
		return serverView{}, err
	}
	profile.PublicKey = key
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return serverView{}, err
	}
	defer finish()
	generation := b.supersedeServerStartup()
	return b.connectServer(ctx, profile, secret, generation)
}

type serverConnection struct {
	id       string
	profile  remote.Profile
	session  remote.FileSession
	path     string
	external *externalServerEdit
}

type serverView struct {
	ID        string           `json:"id"`
	HasDraft  bool             `json:"hasDraft"`
	Name      string           `json:"name"`
	Directory remote.Directory `json:"directory"`
}

func (b *Browser) ConnectStartupServer() (serverView, error) {
	if b.secondary {
		return serverView{}, nil
	}
	profiles, err := b.workspace.ServerProfiles("list", "", remote.Profile{})
	if err != nil {
		return serverView{}, err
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
			return serverView{}, nil
		}
		b.remoteGeneration++
		generation := b.remoteGeneration
		b.remoteStartup = cancel
		b.mu.Unlock()
		view, err := b.connectServer(ctx, profile, "", generation)
		b.mu.Lock()
		superseded := b.remoteGeneration != generation
		if !superseded {
			b.remoteStartup = nil
		}
		b.mu.Unlock()
		if superseded {
			return serverView{}, nil
		}
		return view, err
	}
	return serverView{}, nil
}

// A change to presentation or launch preferences does not create another login.
// Keep the name, endpoint and authentication identity distinct, including rclone config paths.
func connectionIdentity(p remote.Profile) remote.Profile {
	if p.Protocol == "" {
		p.Protocol = "sftp"
	}
	p.Icon, p.Start, p.Credential = "", "", ""
	p.OnDemand, p.AutoStartup = false, false
	return p
}

func (b *Browser) ConnectSavedServer(expected remote.Profile) (serverView, error) {
	profile, err := b.savedServerProfile(expected.Name)
	if err != nil {
		return serverView{}, err
	}
	// A panel click is explicit. OnDemand only controls automatic sidebar connections.
	if profile == nil || *profile != expected {
		return serverView{}, errors.New("服务器配置已更改，请重新打开服务器列表")
	}
	identity := connectionIdentity(expected)
	b.mu.Lock()
	for _, conn := range b.connections {
		if connectionIdentity(conn.profile) == identity {
			id := conn.id
			b.mu.Unlock()
			return b.SelectServer(id)
		}
	}
	b.mu.Unlock()
	return b.ConnectServer(*profile, "")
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

func (b *Browser) connectServer(ctx context.Context, profile remote.Profile, secret string, generation uint64) (serverView, error) {
	if err := ctx.Err(); err != nil {
		return serverView{}, err
	}
	secret, err := b.serverSecret(profile, secret)
	if err != nil {
		return serverView{}, err
	}
	if err := ctx.Err(); err != nil {
		return serverView{}, err
	}
	session, directory, err := openServer(ctx, profile, secret)
	if err != nil {
		return serverView{}, err
	}
	return b.registerServer(ctx, generation, profile, session, directory)
}

func openServer(ctx context.Context, profile remote.Profile, secret string) (remote.FileSession, remote.Directory, error) {
	session, err := remote.ConnectFiles(ctx, profile, secret)
	if err != nil {
		return nil, remote.Directory{}, err
	}
	directory, err := session.List(ctx, profile.Start)
	if err != nil {
		_ = session.Close()
		return nil, remote.Directory{}, err
	}
	return session, directory, nil
}

type reconnectResult struct {
	View     serverView       `json:"view"`
	Profiles []remote.Profile `json:"profiles"`
	Draft    string           `json:"draft"`
	Warning  string           `json:"warning"`
}

func (b *Browser) SaveAndReconnectServer(edit serverProfileEdit, profile remote.Profile, remember bool, secret string) (reconnectResult, error) {
	return b.saveAndReconnectServer(edit, profile, remember, secret, openServer)
}

type serverOpener func(context.Context, remote.Profile, string) (remote.FileSession, remote.Directory, error)

func (b *Browser) saveAndReconnectServer(edit serverProfileEdit, profile remote.Profile, remember bool, secret string, open serverOpener) (reconnectResult, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return reconnectResult{}, err
	}
	defer finish()
	generation := b.supersedeServerStartup()
	old, err := b.prepareServerProfile(edit.Previous, &profile, remember, secret, &edit)
	if err != nil {
		return reconnectResult{}, err
	}
	login := secret
	if remember && secret == "" {
		// A rename still needs the original name for the credential lookup.
		login, err = b.serverSecret(*old, "")
		if err != nil {
			return reconnectResult{}, err
		}
	}
	// Keep the original session and settings usable until the new directory opens.
	if err := ctx.Err(); err != nil {
		return reconnectResult{}, err
	}
	session, directory, err := open(ctx, profile, login)
	if err != nil {
		return reconnectResult{}, err
	}
	// Close the candidate on failure, or the replaced session after the swap.
	toClose := session
	defer func() { _ = toClose.Close() }()

	b.settingsMu.Lock()
	defer b.settingsMu.Unlock()
	b.mu.Lock()
	stale := generation != b.remoteGeneration || ctx.Err() != nil
	uploading := b.upload != nil && b.upload.connection == edit.ID
	b.mu.Unlock()
	if uploading {
		return reconnectResult{}, errors.New("请先完成或取消这台服务器的上传")
	}
	if stale {
		return reconnectResult{}, context.Canceled
	}
	profiles, err := b.commitServerProfile(edit.Previous, profile, secret, &edit, old)
	if profiles == nil {
		return reconnectResult{}, err
	}
	result := reconnectResult{Profiles: profiles}
	if err != nil {
		result.Warning = err.Error()
	}
	b.mu.Lock()
	index := slices.IndexFunc(b.connections, func(c *serverConnection) bool { return c.id == edit.ID })
	if index < 0 {
		b.mu.Unlock()
		return reconnectResult{}, errors.New("配置已保存，原连接已关闭")
	}
	previous := b.connections[index]
	if previous.external != nil {
		result.Draft = previous.external.draft
	}
	next := &serverConnection{id: rand.Text(), profile: profile, session: session}
	b.connections[index] = next
	result.View = b.activateServerLocked(next, directory)
	b.mu.Unlock()
	toClose = previous.session
	return result, nil
}

func (b *Browser) registerServer(ctx context.Context, generation uint64, profile remote.Profile, session remote.FileSession, directory remote.Directory) (serverView, error) {
	b.mu.Lock()
	if b.remoteGeneration != generation || ctx.Err() != nil {
		b.mu.Unlock()
		_ = session.Close()
		return serverView{}, context.Canceled
	}
	conn := &serverConnection{id: rand.Text(), profile: profile, session: session}
	b.connections = append(b.connections, conn)
	view := b.activateServerLocked(conn, directory)
	b.mu.Unlock()
	return view, nil
}

func (b *Browser) activateServerLocked(conn *serverConnection, directory remote.Directory) serverView {
	b.remote = conn
	b.remoteText, b.remoteTextToken = nil, ""
	conn.path = directory.Path
	return serverView{ID: conn.id, Name: conn.profile.Name, HasDraft: conn.external != nil, Directory: directory}
}

// Only expose display fields. A saved profile may contain key paths and credential references.
type connectedServer struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	User     string `json:"user"`
	Port     int    `json:"port"`
	Path     string `json:"path"`
	Active   bool   `json:"active"`
}

type savedServer struct {
	Profile   remote.Profile `json:"profile"`
	Connected bool           `json:"connected"`
}

type serverPanel struct {
	Connected []connectedServer `json:"connected"`
	Saved     []savedServer     `json:"saved"`
}

func (b *Browser) ConnectedServers() []connectedServer {
	return b.serverPanel(nil).Connected
}

func (b *Browser) ServerPanel() (serverPanel, error) {
	profiles, err := b.workspace.ServerProfiles("list", "", remote.Profile{})
	if err != nil {
		return serverPanel{}, err
	}
	return b.serverPanel(profiles), nil
}

func (b *Browser) serverPanel(profiles []remote.Profile) serverPanel {
	b.mu.Lock()
	defer b.mu.Unlock()
	panel := serverPanel{
		Connected: make([]connectedServer, 0, len(b.connections)),
		Saved:     make([]savedServer, 0, len(profiles)),
	}
	live := make(map[remote.Profile]bool, len(b.connections))
	for _, conn := range b.connections {
		p := conn.profile
		live[connectionIdentity(p)] = true
		panel.Connected = append(panel.Connected, connectedServer{ID: conn.id, Name: p.Name, Protocol: p.Protocol,
			Host: p.Host, User: p.User, Port: p.Port, Path: conn.path, Active: conn == b.remote})
	}
	for _, p := range profiles {
		panel.Saved = append(panel.Saved, savedServer{Profile: p, Connected: live[connectionIdentity(p)]})
	}
	return panel
}

func (b *Browser) SelectServer(id string) (serverView, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return serverView{}, err
	}
	defer finish()
	generation := b.supersedeServerStartup()
	b.mu.Lock()
	index := slices.IndexFunc(b.connections, func(c *serverConnection) bool { return c.id == id })
	if index < 0 {
		b.mu.Unlock()
		return serverView{}, errors.New("服务器已断开")
	}
	conn := b.connections[index]
	directory := conn.path
	b.mu.Unlock()

	// Do not redirect transfers until the selected server has returned its listing.
	view, err := conn.session.List(ctx, directory)
	if err != nil {
		return serverView{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if generation != b.remoteGeneration || ctx.Err() != nil {
		return serverView{}, context.Canceled
	}
	return b.activateServerLocked(conn, view), nil
}

func (b *Browser) DisconnectServer(id string) string {
	b.mu.Lock()
	index := slices.IndexFunc(b.connections, func(c *serverConnection) bool { return c.id == id })
	if index < 0 {
		b.mu.Unlock()
		return ""
	}
	conn := b.connections[index]
	if b.upload != nil && b.upload.connection == id {
		b.upload.cancel()
	}
	// A server may be unreachable. Keep external edits accessible even then.
	var draft string
	if conn.external != nil {
		draft = conn.external.draft
	}
	b.remoteGeneration++
	b.connections = slices.Delete(b.connections, index, index+1)
	if b.remote == conn {
		b.remote = nil
		b.remoteText, b.remoteTextToken = nil, ""
	}
	b.mu.Unlock()
	_ = conn.session.Close()
	return draft
}

func (b *Browser) closeServers() {
	b.mu.Lock()
	b.remoteGeneration++
	if b.remoteStartup != nil {
		b.remoteStartup()
		b.remoteStartup = nil
	}
	if b.upload != nil {
		b.upload.cancel()
	}
	connections := b.connections
	b.connections, b.remote = nil, nil
	b.remoteText, b.remoteTextToken = nil, ""
	b.mu.Unlock()
	for _, conn := range connections {
		_ = conn.session.Close()
	}
}

func (b *Browser) activeServer() (remote.FileSession, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.remote == nil {
		return nil, errors.New("connect a server first")
	}
	return b.remote.session, nil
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
	view, err := session.List(ctx, directory)
	if err != nil {
		return remote.Directory{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.remote == nil || b.remote.session != session || ctx.Err() != nil {
		return remote.Directory{}, context.Canceled
	}
	b.remote.path = view.Path
	return view, nil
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
	if b.remote == nil || b.remote.session != session || ctx.Err() != nil {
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
	edit, conn, currentToken := b.remoteText, b.remote, b.remoteTextToken
	b.mu.Unlock()
	if conn == nil || edit == nil || token == "" || token != currentToken {
		return errors.New("open the remote editor again before saving")
	}
	if err := edit.Save(ctx, conn.session, content); err != nil {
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
	return b.UploadServerFile("", "", directory, pane, revision, row, move)
}

type serverUpload struct {
	id, connection string
	cancel         context.CancelFunc
}

func (b *Browser) CancelServerUpload(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.upload == nil || b.upload.id != id {
		return false
	}
	b.upload.cancel()
	return true
}

// UploadServerFile pins the destination before doing I/O. Browsing and other
// foreground operations own a separate cancellation slot.
func (b *Browser) UploadServerFile(id, connection, directory string, pane int, revision uint64, row int, move bool) (string, error) {
	if !path.IsAbs(directory) {
		return "", errors.New("remote destination must be absolute")
	}
	b.mu.Lock()
	if b.upload != nil || b.installing || b.restartUpdate != nil {
		b.mu.Unlock()
		return "", errors.New("已有上传或更新任务正在进行")
	}
	conn := b.remote
	if conn == nil || (connection != "" && (conn.id != connection || conn.path != directory)) {
		b.mu.Unlock()
		return "", errors.New("服务器或目标目录已变更，请重新选择")
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.upload = &serverUpload{id: id, connection: conn.id, cancel: cancel}
	b.mu.Unlock()
	defer func() {
		cancel()
		b.mu.Lock()
		b.upload = nil
		b.mu.Unlock()
	}()
	source, info, err := b.workspace.SelectedPath(pane, revision, row)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("only regular files can be uploaded")
	}
	destination := path.Join(directory, filepath.Base(source))
	var last time.Time
	progress := func(sent int64) {
		if b.ctx == nil || id == "" || (sent != 0 && sent != info.Size() && time.Since(last) < 120*time.Millisecond) {
			return
		}
		last = time.Now()
		wailsruntime.EventsEmit(b.ctx, "xfolder:server-upload", id, filepath.Base(source), sent, info.Size())
	}
	progress(0)
	location, err := remote.UploadFileWithProgress(ctx, conn.session, fileops.LocalItem{Path: source, Info: info}, destination, progress)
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
