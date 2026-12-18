package remote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"xfolder/internal/fileops"
)

func testSSHKey(t *testing.T) (ed25519.PrivateKey, ssh.Signer) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return private, signer
}

func TestPublicIdentity(t *testing.T) {
	private, signer := testSSHKey(t)
	other, second := testSSHKey(t)
	key := publicKeyText(signer.PublicKey())
	if got, err := NormalizePublicKey(key + " comment\r\n"); err != nil || got != key {
		t.Fatalf("normalize: %q, %v", got, err)
	}
	for _, input := range []string{"invalid", "-----BEGIN OPENSSH PRIVATE KEY-----", key + "\n" + key, "restrict " + key} {
		if _, err := NormalizePublicKey(input); err == nil {
			t.Fatal("accepted invalid public key input")
		}
	}
	ring := agent.NewKeyring()
	for _, k := range []ed25519.PrivateKey{other, private} {
		if err := ring.Add(agent.AddedKey{PrivateKey: k}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := agentSigners(ring, key); err != nil || len(got) != 1 || publicKeyText(got[0].PublicKey()) != key {
		t.Fatal("agent must only return the pinned signer")
	}
	if got, err := agentSigners(ring, ""); err != nil || len(got) != 2 {
		t.Fatal("legacy agent profiles should retain all signers")
	}
	if err := ring.Remove(second.PublicKey()); err != nil {
		t.Fatal(err)
	}
	if _, err := agentSigners(ring, publicKeyText(second.PublicKey())); err == nil {
		t.Fatal("agent silently fell back to a different identity")
	}
}

func TestSFTPHostAndLogin(t *testing.T) {
	_, host := testSSHKey(t)
	private, login := testSSHKey(t)
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(file, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	var offered atomic.Int32
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		offered.Add(1)
		if meta.User() == "tester" && publicKeyText(k) == publicKeyText(login.PublicKey()) {
			return nil, nil
		}
		return nil, errors.New("unknown identity")
	}}
	cfg.AddHostKey(host)
	port := startTestSFTP(t, cfg)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	p := Profile{Name: "test", User: "tester", Host: "127.0.0.1", Port: port,
		Protocol: "sftp", Auth: "key", KeyFile: file, PublicKey: publicKeyText(login.PublicKey())}
	if err := p.Validate(); err == nil {
		t.Fatal("unverified profiles cannot be saved or connected")
	}
	digest, err := SFTPHostFingerprint(ctx, p.Host, p.Port)
	if err != nil || digest != ssh.FingerprintSHA256(host.PublicKey()) || offered.Load() != 0 {
		t.Fatalf("host verification failed: %v %s", err, digest)
	}
	p.Fingerprint = ssh.FingerprintSHA256(login.PublicKey())
	if _, err := Connect(ctx, p, ""); err == nil || !strings.Contains(err.Error(), "主机指纹不匹配") || offered.Load() != 0 {
		t.Fatalf("expected changed host to fail before auth: %v", err)
	}
	p.Fingerprint = digest
	p.PublicKey = publicKeyText(host.PublicKey())
	if _, err := Connect(ctx, p, ""); err == nil || !strings.Contains(err.Error(), "私钥与指定公钥不匹配") || offered.Load() != 0 {
		t.Fatalf("expected mismatched key rejection: %v", err)
	}
	p.PublicKey = publicKeyText(login.PublicKey())
	session, err := Connect(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if offered.Load() == 0 {
		t.Fatal("no public key authentication")
	}
}

// The in-memory handler otherwise stores a disconnected handle's TransferError
// on the shared inode, making the same file unreadable on all future sessions.
type testHandles struct {
	sftp.FileReader
	sftp.OpenFileWriter
}

func (h testHandles) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	f, err := h.FileReader.Fileread(r)
	return struct{ io.ReaderAt }{f}, err
}
func (h testHandles) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	f, err := h.OpenFileWriter.Filewrite(r)
	return struct{ io.WriterAt }{f}, err
}
func startTestSFTP(t *testing.T, cfg *ssh.ServerConfig) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	files := sftp.InMemHandler()
	handles := testHandles{files.FileGet, files.FilePut.(sftp.OpenFileWriter)}
	files.FileGet, files.FilePut = handles, handles
	go func() {
		for {
			socket, err := listener.Accept()
			if err != nil {
				return
			}
			go serveTestSFTP(socket, cfg, files)
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

func serveTestSFTP(socket net.Conn, cfg *ssh.ServerConfig, files sftp.Handlers) {
	defer socket.Close()
	_ = socket.SetDeadline(time.Now().Add(10 * time.Second))
	conn, channels, requests, err := ssh.NewServerConn(socket, cfg)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(requests)
	for channel := range channels {
		go serveTestChannel(channel, files)
	}
}

func serveTestChannel(channel ssh.NewChannel, files sftp.Handlers) {
	if channel.ChannelType() != "session" {
		return
	}
	stream, reqs, err := channel.Accept()
	if err != nil {
		return
	}
	defer stream.Close()
	for req := range reqs {
		switch req.Type {
		case "subsystem":
			_ = req.Reply(true, nil)
			server := sftp.NewRequestServer(stream, files)
			defer server.Close()
			_ = server.Serve()
			return
		case "pty-req":
			var pty struct {
				Term                      string
				Cols, Rows, Width, Height uint32
				Modes                     string
			}
			_ = req.Reply(ssh.Unmarshal(req.Payload, &pty) == nil && pty.Term == "xterm-256color" && pty.Cols == 90 && pty.Rows == 24, nil)
		case "shell":
			_ = req.Reply(true, nil)
			go io.Copy(stream, stream)
		case "window-change":
			var resize struct{ Cols, Rows, Width, Height uint32 }
			if ssh.Unmarshal(req.Payload, &resize) == nil {
				fmt.Fprintf(stream, "%dx%d", resize.Cols, resize.Rows)
			}
		default:
			_ = req.Reply(false, nil)
		}
	}
}

func TestPasswordLoginFeedback(t *testing.T) {
	_, host := testSSHKey(t)
	var calls atomic.Int32
	cfg := &ssh.ServerConfig{PasswordCallback: func(meta ssh.ConnMetadata, secret []byte) (*ssh.Permissions, error) {
		calls.Add(1)
		if meta.User() == "root" && string(secret) == "local test only" {
			return nil, nil
		}
		return nil, errors.New("rejected")
	}}
	cfg.AddHostKey(host)
	p := Profile{Name: "test", Host: "127.0.0.1", Port: startTestSFTP(t, cfg), Protocol: "sftp",
		Auth: "password", Fingerprint: ssh.FingerprintSHA256(host.PublicKey())}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, test := range []struct {
		user, secret, want string
		count              int32
	}{
		{"Root", "", "请输入 SFTP 登录密码", 0},
		{"Root", "local test only", "小写「root」", 1},
		{"root", "incorrect", "允许 root 使用密码登录", 2},
		{"tester", "incorrect", "用户名大小写", 3},
		{"root", "local test only", "", 4},
	} {
		p.User = test.user
		session, err := Connect(ctx, p, test.secret)
		if session != nil {
			session.Close()
		}
		if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
			t.Fatalf("expected %q, got %v", test.want, err)
		}
		if calls.Load() != test.count {
			t.Fatalf("unexpected password attempts: %d", calls.Load())
		}
	}
	keyOnly := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
		return nil, errors.New("not authorized")
	}}
	keyOnly.AddHostKey(host)
	p.Port = startTestSFTP(t, keyOnly)
	if _, err := Connect(ctx, p, "local test only"); err == nil || !strings.Contains(err.Error(), "请选择公钥登录") {
		t.Fatalf("expected key-only prompt, got %v", err)
	}
}

func TestShellAndFileTransfer(t *testing.T) {
	_, host := testSSHKey(t)
	cfg := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil }}
	cfg.AddHostKey(host)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	server, err := Connect(ctx, Profile{Name: "test", Host: "127.0.0.1", User: "test", Port: startTestSFTP(t, cfg),
		Protocol: "sftp", Auth: "password", Fingerprint: ssh.FingerprintSHA256(host.PublicKey())}, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	dir, err := server.List(ctx, "/")
	if err != nil || dir.ShellID == "" {
		t.Fatalf("list: %v", err)
	}
	if _, err := server.OpenShell("stale", 90, 24); err == nil {
		t.Fatal("stale connection accepted")
	}
	shell, err := server.OpenShell(dir.ShellID, 90, 24)
	if err != nil {
		t.Fatal(err)
	}
	read := func(want string) {
		t.Helper()
		buf := make([]byte, len(want))
		if _, err := io.ReadFull(shell, buf); err != nil || string(buf) != want {
			t.Fatalf("read %q: %v", buf, err)
		}
	}
	if _, err := io.WriteString(shell, "终端\r"); err != nil {
		t.Fatal(err)
	}
	read("终端\r")
	if err := shell.Resize(101, 33); err != nil {
		t.Fatal(err)
	}
	read("101x33")
	name := "test.txt"
	src := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(src, []byte("上下传"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	item := fileops.LocalItem{Path: src, Info: info}
	// Exercise a real SSH connection while a multi-packet upload is in flight.
	large := filepath.Join(t.TempDir(), "large.bin")
	if err := os.WriteFile(large, make([]byte, 256<<10), 0600); err != nil {
		t.Fatal(err)
	}
	bigInfo, err := os.Stat(large)
	if err != nil {
		t.Fatal(err)
	}
	transfer, stop := context.WithCancel(ctx)
	defer stop()
	var sent int64
	_, err = UploadFileWithProgress(transfer, server, fileops.LocalItem{Path: large, Info: bigInfo}, "/cancel.bin", func(n int64) {
		if n <= sent || n >= bigInfo.Size() {
			t.Fatalf("invalid intermediate progress %d", n)
		}
		sent = n
		if _, err := server.List(ctx, "/"); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(shell, "live"); err != nil {
			t.Fatal(err)
		}
		read("live")
		stop()
	})
	if !errors.Is(err, context.Canceled) || sent == 0 {
		t.Fatalf("cancel at %d: %v", sent, err)
	}
	if listing, err := server.List(ctx, "/"); err != nil || len(listing.Items) != 0 {
		t.Fatalf("after cancel: %+v %v", listing, err)
	}
	sent = 0
	if _, err := UploadFileWithProgress(ctx, server, item, "/"+name, func(n int64) { sent = n }); err != nil {
		t.Fatal(err)
	}
	if sent != info.Size() {
		t.Fatalf("uploaded %d of %d", sent, info.Size())
	}
	if _, err := UploadFile(ctx, server, item, "/"+name); err == nil {
		t.Fatal("overwrote existing remote file")
	}
	server.hardlink = false
	if _, err := UploadFile(ctx, server, item, "/fallback.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := UploadFile(ctx, server, item, "/fallback.txt"); err == nil {
		t.Fatal("standard rename overwrote existing file")
	}
	again, err := server.List(ctx, "/")
	if err != nil || !again.Writable || len(again.Items) != 2 || again.ShellID != dir.ShellID {
		t.Fatalf("unexpected listing after transfer: %+v %v", again, err)
	}
	// Stop one download between packets. Other transfers and Shell must survive.
	if _, err := UploadFile(ctx, server, fileops.LocalItem{Path: large, Info: bigInfo}, "/large.bin"); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	download, cancelDownload := context.WithCancel(ctx)
	defer cancelDownload()
	var received int64
	download = WithTransferProgress(download, func(n, total int64) {
		received = n
		if n > 0 {
			cancelDownload()
		}
	})
	if _, err := server.Download(download, "/large.bin", target); !errors.Is(err, context.Canceled) || received == 0 || received >= bigInfo.Size() {
		t.Fatalf("download cancelled at %d: %v", received, err)
	}
	if _, err := os.Stat(filepath.Join(target, "large.bin")); !os.IsNotExist(err) {
		t.Fatal("partial file published", err)
	}
	ready, resume, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	received = 0
	go func() {
		tracked := WithTransferProgress(ctx, func(n, total int64) {
			if n > 0 && received == 0 {
				close(ready)
				select {
				case <-resume:
				case <-ctx.Done():
				}
			}
			received = n
		})
		_, err := server.Download(tracked, "/large.bin", target)
		done <- err
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("no progress: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := server.Download(ctx, "/"+name, target); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(shell, "ok"); err != nil {
		t.Fatal(err)
	}
	read("ok")
	close(resume)
	if err := <-done; err != nil || received != bigInfo.Size() {
		t.Fatalf("resumed download %d: %v", received, err)
	}
	_ = shell.Close()
	dst := t.TempDir()
	if _, err := server.Download(ctx, "/"+name, dst); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dst, name)); err != nil || string(data) != "上下传" {
		t.Fatalf("download: %q %v", data, err)
	}
}

func TestTransferSFTPRestart(t *testing.T) {
	_, host := testSSHKey(t)
	cfg := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil }}
	cfg.AddHostKey(host)
	profile := Profile{Name: "test", Host: "127.0.0.1", User: "test", Port: startTestSFTP(t, cfg), Protocol: "sftp", Auth: "password", Fingerprint: ssh.FingerprintSHA256(host.PublicKey())}
	connect := func() *Session {
		s, err := Connect(t.Context(), profile, "test")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	data := make([]byte, 512<<10)
	rand.Read(data)
	name := filepath.Join(t.TempDir(), "a.bin")
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(name)
	item := fileops.LocalItem{Path: name, Info: info}
	first := connect()
	for _, folder := range []string{"/tree", "/tree/nested", "/tree/nested", "/tree/empty"} {
		if err := EnsureFolder(t.Context(), first, folder); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	ctx := WithCheckpoint(t.Context(), dir)
	_, err := UploadFileWithProgress(ctx, first, item, "/tree/nested/a.bin", func(n int64) {
		if n > 128<<10 {
			first.socket.Close()
		}
	})
	if err == nil {
		t.Fatal("upload did not stop")
	}
	first.Close()
	second := connect()
	var start int64 = -1
	_, err = UploadFileWithProgress(WithCheckpoint(t.Context(), dir), second, item, "/tree/nested/a.bin", func(n int64) {
		if start < 0 {
			start = n
		}
	})
	if err != nil || start <= 0 || start >= info.Size() {
		t.Fatalf("upload resumed at %d: %v", start, err)
	}
	target, cache := t.TempDir(), t.TempDir()
	var received int64
	// The loopback SFTP client can prefetch the entire file. Stop the
	// checkpoint writer too, so buffered reads cannot drain past the cut.
	stream, interrupt := context.WithCancel(WithCheckpoint(t.Context(), cache))
	defer interrupt()
	download := WithTransferProgress(stream, func(n, total int64) {
		received = n
		if n >= 128<<10 {
			interrupt()
			second.socket.Close()
		}
	})
	_, err = second.Download(download, "/tree/nested/a.bin", target)
	if err == nil || received <= 0 || received >= info.Size() {
		t.Fatalf("network loss at %d: %v", received, err)
	}
	if _, err := os.Stat(filepath.Join(target, "a.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial published")
	}
	third := connect()
	start = -1
	resume := WithTransferProgress(WithCheckpoint(t.Context(), cache), func(n, total int64) {
		if start < 0 {
			start = n
		}
	})
	result, err := third.Download(resume, "/tree/nested/a.bin", target)
	if err != nil || start != received {
		t.Fatalf("download resumed at %d, want %d: %v", start, received, err)
	}
	got, err := os.ReadFile(result.Destination)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("resumed file mismatch: %v", err)
	}
}
