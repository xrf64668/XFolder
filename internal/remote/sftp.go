package remote

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"xfolder/internal/fileops"
)

type Profile struct {
	Program     string `json:"program"`
	Protocol    string `json:"protocol"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Fingerprint string `json:"fingerprint"`
	Auth        string `json:"auth"`
	KeyFile     string `json:"keyFile"`
	PublicKey   string `json:"publicKey,omitempty"`
	Start       string `json:"start"`
	Icon        string `json:"icon,omitempty"`
	AutoStartup bool   `json:"autoStartup,omitempty"`
	OnDemand    bool   `json:"onDemand,omitempty"`
	Credential  string `json:"credential,omitempty"`
}

type Entry struct {
	Name      string `json:"name"`
	Directory bool   `json:"directory"`
	Regular   bool   `json:"regular"`
	Size      int64  `json:"size"`
}

type Directory struct {
	ShellID      string `json:"shellId,omitempty"`
	Writable     bool   `json:"writable"`
	UniqueUpload bool   `json:"uniqueUpload,omitempty"`
	Movable      bool   `json:"movable,omitempty"`
	Shareable    bool   `json:"shareable"`
	TextEdit     bool   `json:"textEdit"`
	Path         string `json:"path"
 "path/filepath"`
	Items []Entry `json:"items"`
}

type Session struct {
	shellID   string
	hardlink  bool
	client    *sftp.Client
	transport *ssh.Client
	socket    net.Conn
}

func (profile Profile) Validate() error {
	if profile.PublicKey != "" {
		if (profile.Protocol != "" && profile.Protocol != "sftp") || (profile.Auth != "key" && profile.Auth != "agent") {
			return errors.New("仅 SFTP 公钥登录可指定公钥")
		}
		if key, err := NormalizePublicKey(profile.PublicKey); err != nil || key != profile.PublicKey {
			return errors.New("请选择单个 OpenSSH 公钥")
		}
	}
	switch profile.Icon {
	case "", "network", "folder", "storage":
	default:
		return errors.New("unknown server icon")
	}
	if profile.Credential != "" {
		if _, err := hex.DecodeString(profile.Credential); err != nil || len(profile.Credential) != 32 || !profile.CanStoreCredential() {
			return errors.New("invalid saved credential reference")
		}
	}
	if (profile.AutoStartup || profile.OnDemand) && !profile.CanConnectUnattended() {
		return errors.New("automatic connection requires a saved credential, rclone, SSH Agent or a private key available without a passphrase")
	}
	if profile.Protocol == "rclone" {
		return validateRclone(profile)
	}
	if strings.TrimSpace(profile.Name) == "" || strings.TrimSpace(profile.User) == "" ||
		profile.Host == "" || strings.ContainsAny(profile.Host, "\\/ \t\r\n") || profile.Port < 1 || profile.Port > 65535 {
		return errors.New("profile requires a name, host, port and user")
	}
	if profile.Start != "" && !path.IsAbs(profile.Start) {
		return errors.New("the remote starting folder must be absolute")
	}
	if profile.Protocol == "webdav" {
		return nil
	}
	if profile.Protocol != "" && profile.Protocol != "sftp" {
		return errors.New("unknown server protocol")
	}
	if profile.Fingerprint == "" {
		return errors.New("请填写已核验的 SFTP 服务器主机指纹（SHA256:…）。")
	}
	value, marked := strings.CutPrefix(profile.Fingerprint, "SHA256:")
	digest, err := base64.RawStdEncoding.DecodeString(value)
	if !marked || err != nil || len(digest) != 32 {
		return errors.New("SFTP 主机指纹格式无效。请粘贴服务器管理员提供的完整 SHA256 指纹（含 SHA256: 前缀）。")
	}

	switch profile.Auth {
	case "key":
		if strings.TrimSpace(profile.KeyFile) == "" || strings.Contains(profile.KeyFile, "PRIVATE KEY-----") {
			return errors.New("请选择本机私钥文件")
		}
		return nil
	case "password", "agent":
		return nil
	}
	return errors.New("unknown SFTP authentication method")
}

func (profile Profile) CanConnectUnattended() bool {
	return profile.Credential != "" && profile.CanStoreCredential() || profile.Protocol == "rclone" ||
		(profile.Protocol == "" || profile.Protocol == "sftp") && (profile.Auth == "agent" || profile.Auth == "key")
}

func (profile Profile) CanStoreCredential() bool {
	return profile.Protocol == "webdav" ||
		(profile.Protocol == "" || profile.Protocol == "sftp") && (profile.Auth == "password" || profile.Auth == "key")
}

func Connect(ctx context.Context, profile Profile, secret string) (*Session, error) {
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	method, closeAuth, err := authentication(ctx, profile, secret)
	if err != nil {
		return nil, err
	}
	defer closeAuth()
	config := &ssh.ClientConfig{User: profile.User, Auth: []ssh.AuthMethod{method},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			actual := ssh.FingerprintSHA256(key)
			if subtle.ConstantTimeCompare([]byte(actual), []byte(profile.Fingerprint)) != 1 {
				return fmt.Errorf("SFTP 主机指纹不匹配。服务器本次提供 %s，请与服务器管理员核对后再连接", actual)
			}
			return nil
		}}
	// Diagnose the selected method only. Never try a different username or
	// send a password again after the server has rejected it.
	var loginErr error
	if profile.Auth == "password" {
		config.AuthCallback = func(state *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
			loginErr = passwordLoginError(profile.User, state)
			return nil, loginErr
		}
	}
	socket, address, err := dialSSH(ctx, profile.Host, profile.Port)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	_ = socket.SetDeadline(time.Now().Add(20 * time.Second))
	connection, channels, requests, err := ssh.NewClientConn(socket, address, config)
	if err != nil {
		_ = socket.Close()
		if loginErr != nil {
			return nil, loginErr
		}
		return nil, err
	}
	transport := ssh.NewClient(connection, channels, requests)
	client, err := sftp.NewClient(transport)
	if err != nil {
		_ = transport.Close()
		return nil, err
	}
	_ = socket.SetDeadline(time.Time{})
	if err := ctx.Err(); err != nil {
		_ = transport.Close()
		return nil, err
	}
	_, hardlink := client.HasExtension("hardlink@openssh.com")
	return &Session{shellID: rand.Text(), hardlink: hardlink, client: client, transport: transport, socket: socket}, nil
}

func passwordLoginError(user string, state *ssh.ClientAuthContext) error {
	switch {
	case len(state.PartialSuccessMethods) > 0:
		return errors.New("密码验证已通过，服务器还要求额外认证。请使用支持该认证方式的 SSH 客户端。")
	case slices.Contains(state.TriedMethods, "password"):
		if strings.EqualFold(user, "root") && user != "root" {
			return fmt.Errorf("密码登录被拒绝。当前用户名为「%s」，Linux 默认管理员账户通常为小写「root」。请核对用户名和密码。", user)
		}
		if user == "root" {
			return errors.New("密码登录被拒绝。请核对密码，并确认服务器允许 root 使用密码登录。")
		}
		return errors.New("密码登录被拒绝。请核对用户名大小写、密码和账户登录权限。")
	case slices.Contains(state.AllowedMethods, "password"):
		return nil
	case slices.Contains(state.AllowedMethods, "publickey"):
		return errors.New("服务器当前未提供密码登录，请选择公钥登录。")
	case slices.Contains(state.AllowedMethods, "keyboard-interactive"):
		return errors.New("服务器要求交互式认证，请使用支持该方式的 SSH 客户端。")
	default:
		return errors.New("服务器当前未提供密码登录，请核对账户和登录方式。")
	}
}

func authentication(ctx context.Context, profile Profile, secret string) (ssh.AuthMethod, func(), error) {
	nop := func() {}
	switch profile.Auth {
	case "password":
		if secret == "" {
			return nil, nop, errors.New("请输入 SFTP 登录密码。")
		}
		return ssh.Password(secret), nop, nil
	case "key":
		info, err := os.Stat(profile.KeyFile)
		if err != nil {
			return nil, nop, err
		}
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return nil, nop, errors.New("select a regular SSH private key below 1 MiB")
		}
		data, err := os.ReadFile(profile.KeyFile)
		if err != nil {
			return nil, nop, err
		}
		defer clear(data)
		var signer ssh.Signer
		if secret != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(data, []byte(secret))
		} else {
			signer, err = ssh.ParsePrivateKey(data)
		}
		if err != nil {
			return nil, nop, err
		}
		if profile.PublicKey != "" && publicKeyText(signer.PublicKey()) != profile.PublicKey {
			return nil, nop, errors.New("本机私钥与指定公钥不匹配，请重新选择")
		}
		return ssh.PublicKeys(signer), nop, nil
	case "agent":
		socket := os.Getenv("SSH_AUTH_SOCK")
		if socket == "" {
			return nil, nop, errors.New("SSH_AUTH_SOCK is unavailable")
		}
		connection, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
		if err != nil {
			return nil, nop, err
		}
		_ = connection.SetDeadline(time.Now().Add(15 * time.Second))
		client := agent.NewClient(connection)
		return ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
			return agentSigners(client, profile.PublicKey)
		}), func() { _ = connection.Close() }, nil
	default:
		return nil, nop, errors.New("invalid authentication method")
	}
}

func ConnectionLost(err error) bool {
	var netErr net.Error
	return errors.Is(err, sftp.ErrSSHFxConnectionLost) || errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) || errors.As(err, &netErr)
}

func (s *Session) Close() error { return s.transport.Close() }

func (s *Session) cancelWith(ctx context.Context) func() {
	// Background jobs share this socket with other files, browsing and Shell.
	if transferProgress(ctx) != nil {
		return func() {}
	}
	stop := context.AfterFunc(ctx, func() { _ = s.socket.Close() })
	_ = s.socket.SetDeadline(time.Now().Add(5 * time.Minute))
	return func() {
		stop()
		_ = s.socket.SetDeadline(time.Time{})
	}
}

func (s *Session) List(ctx context.Context, directory string) (Directory, error) {
	defer s.cancelWith(ctx)()
	if directory == "" {
		var err error
		directory, err = s.client.Getwd()
		if err != nil {
			return Directory{}, err
		}
	}
	resolved, err := s.client.RealPath(directory)
	if err != nil {
		return Directory{}, err
	}
	entries, err := s.client.ReadDirContext(ctx, resolved)
	if err != nil {
		return Directory{}, err
	}
	contents := Directory{ShellID: s.shellID, Writable: true, Movable: true, Path: resolved, Items: make([]Entry, 0, len(entries))}
	for _, entry := range entries {
		contents.Items = append(contents.Items, Entry{entry.Name(), entry.IsDir(), entry.Mode().IsRegular(), entry.Size()})
	}
	return contents, nil
}

func (s *Session) Download(ctx context.Context, source, target string) (fileops.Result, error) {
	defer s.cancelWith(ctx)()
	info, err := s.client.Lstat(source)
	if err != nil {
		return fileops.Result{}, err
	}
	if !info.Mode().IsRegular() {
		return fileops.Result{}, errors.New("select a regular remote file")
	}
	if checkpointDir(ctx) != "" {
		return s.downloadPartial(ctx, source, target, info)
	}
	input, err := s.client.Open(source)
	if err != nil {
		return fileops.Result{}, err
	}
	defer input.Close()
	return fileops.ReceiveFile(ctx, target, path.Base(source), func(output *os.File) error {
		size, err := io.Copy(downloadOutput(ctx, output, 0, info.Size()), input)
		if err != nil {
			return err
		}
		current, err := s.client.Lstat(source)
		if err != nil {
			return err
		}
		if size != info.Size() || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) || !current.Mode().IsRegular() {
			return fileops.ErrSourceChanged
		}
		return nil
	})
}

func (s *Session) ReadPrefix(ctx context.Context, source string, limit int64) ([]byte, error) {
	defer s.cancelWith(ctx)()
	info, err := s.client.Lstat(source)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("select a regular file")
	}
	input, err := s.client.Open(source)
	if err != nil {
		return nil, err
	}
	defer input.Close()
	data, err := io.ReadAll(io.LimitReader(input, limit))
	if err != nil {
		return nil, err
	}
	current, err := s.client.Lstat(source)
	if err != nil {
		return nil, err
	}
	if !current.Mode().IsRegular() || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return nil, fileops.ErrSourceChanged
	}
	return data, nil
}

func (s *Session) Upload(ctx context.Context, source fileops.LocalItem, destination string, progress func(int64)) (staging string, operationErr error) {
	// A background upload shares this transport with browsing and Shell.
	// Check cancellation between packets without closing the shared socket.
	if progress == nil {
		defer s.cancelWith(ctx)()
	}
	if _, err := s.client.Lstat(destination); err == nil {
		return "", os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	file, err := os.Open(source.Path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !current.Mode().IsRegular() || !os.SameFile(current, source.Info) {
		return "", fileops.ErrSourceChanged
	}
	dir := checkpointDir(ctx)
	token := rand.Text()
	if dir != "" {
		token = filepath.Base(dir)
		if current.Size() != source.Info.Size() || !current.ModTime().Equal(source.Info.ModTime()) {
			return "", fileops.ErrSourceChanged
		}
	}
	temp := path.Join(path.Dir(destination), ".xfolder-upload-"+token)
	var offset int64
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if dir != "" {
		if prior, statErr := s.client.Lstat(temp); statErr == nil {
			if !prior.Mode().IsRegular() || prior.Size() > current.Size() {
				return "", fileops.ErrSourceChanged
			}
			offset = prior.Size()
			flags = os.O_RDWR
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return "", statErr
		}
	}
	out, err := s.client.OpenFile(temp, flags)
	if err != nil {
		return "", err
	}
	renamed := false
	defer func() {
		if renamed || (dir != "" && operationErr != nil && context.Cause(ctx) != context.Canceled) {
			return
		}
		if err := s.client.Remove(temp); err != nil {
			staging = temp
			operationErr = errors.Join(operationErr, fmt.Errorf("could not remove remote staging file %s: %w", temp, err))
		}
	}()
	if offset > 0 {
		if err = sameBoundary(file, out, offset); err == nil {
			_, err = file.Seek(offset, io.SeekStart)
		}
		if err == nil {
			_, err = out.Seek(offset, io.SeekStart)
		}
		if err != nil {
			out.Close()
			return "", err
		}
	}
	if progress != nil && dir != "" {
		report := progress
		report(offset)
		progress = func(n int64) { report(offset + n) }
	}
	size, err := io.Copy(out, uploadBody(ctx, file, progress))
	size += offset
	if err == nil {
		if _, ok := s.client.HasExtension("fsync@openssh.com"); ok {
			err = out.Sync()
		}
	}
	if err := errors.Join(err, out.Close()); err != nil {
		return "", err
	}
	after, err := os.Lstat(source.Path)
	if err != nil || !os.SameFile(current, after) || size != current.Size() || after.Size() != current.Size() || !after.ModTime().Equal(current.ModTime()) {
		return "", fileops.ErrSourceChanged
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.hardlink {
		return "", s.client.Link(temp, destination)
	}
	// Standard SFTP rename, unlike PosixRename, must reject an existing target.
	if _, err := s.client.Lstat(destination); err == nil {
		return "", os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	err = s.client.Rename(temp, destination)
	renamed = err == nil
	return "", err
}
