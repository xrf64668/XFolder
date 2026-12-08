package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"xfolder/internal/fileops"
)

func TestSFTPLoopbackHostKeyTransfersAndConflicts(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	password := rand.Text()
	config := &ssh.ServerConfig{
		PasswordCallback: func(meta ssh.ConnMetadata, received []byte) (*ssh.Permissions, error) {
			if meta.User() == "xfolder" && string(received) == password {
				return nil, nil
			}
			return nil, errors.New("bad test credential")
		},
	}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			socket, err := listener.Accept()
			if err != nil {
				return
			}
			go serveSFTPFixture(socket, config)
		}
	}()
	remoteDir, localDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(remoteDir, "from-server.txt"), []byte("remote bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := Profile{Name: "test", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, User: "xfolder", Auth: "password",
		Start: filepath.ToSlash(remoteDir), Fingerprint: ssh.FingerprintSHA256(signer.PublicKey())}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wrong := profile
	wrong.Fingerprint = "SHA256:" + strings.Repeat("A", 43)
	if _, err := Connect(ctx, wrong, password); err == nil || !strings.Contains(err.Error(), "host key mismatch") {
		t.Fatalf("host key check: %v", err)
	}
	if _, err := Connect(ctx, profile, "wrong"); err == nil {
		t.Fatal("incorrect password was accepted")
	}
	session, err := Connect(ctx, profile, password)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.List(ctx, profile.Start)
	if err != nil || len(list.Items) != 1 || list.Items[0].Name != "from-server.txt" {
		t.Fatalf("list: %+v %v", list, err)
	}
	download := list.Path + "/from-server.txt"
	if prefix, err := session.ReadPrefix(ctx, download, 6); err != nil || string(prefix) != "remote" {
		t.Fatalf("preview prefix: %q %v", prefix, err)
	}
	got, err := session.Download(ctx, download, localDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Download(ctx, download, localDir); !errors.Is(err, os.ErrExist) {
		t.Fatalf("local conflict: %v", err)
	}
	if data, err := os.ReadFile(got.Destination); err != nil || string(data) != "remote bytes" {
		t.Fatalf("downloaded bytes: %q %v", data, err)
	}
	local := filepath.Join(localDir, "local.txt")
	if err := os.WriteFile(local, []byte("local bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(local)
	if err != nil {
		t.Fatal(err)
	}
	item := fileops.LocalItem{Path: local, Info: info}
	target := list.Path + "/local.txt"
	if _, err := session.Upload(ctx, item, target); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Upload(ctx, item, target); !errors.Is(err, os.ErrExist) {
		t.Fatalf("remote conflict: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(remoteDir, "local.txt")); err != nil || string(data) != "local bytes" {
		t.Fatalf("uploaded bytes: %q %v", data, err)
	}
	if entries, err := os.ReadDir(remoteDir); err != nil || len(entries) != 2 {
		t.Fatalf("remote staging state: %v %v", entries, err)
	}
}

func serveSFTPFixture(socket net.Conn, config *ssh.ServerConfig, options ...sftp.ServerOption) {
	defer socket.Close()
	connection, channels, requests, err := ssh.NewServerConn(socket, config)
	if err != nil {
		return
	}
	defer connection.Close()
	go ssh.DiscardRequests(requests)
	for channel := range channels {
		if channel.ChannelType() != "session" {
			_ = channel.Reject(ssh.UnknownChannelType, "session required")
			continue
		}
		stream, requests, err := channel.Accept()
		if err != nil {
			return
		}
		defer stream.Close()
		request, more := <-requests
		if !more || request.Type != "subsystem" || !strings.HasSuffix(string(request.Payload), "sftp") {
			return
		}
		_ = request.Reply(true, nil)
		go ssh.DiscardRequests(requests)
		server, err := sftp.NewServer(stream, options...)
		if err == nil {
			defer server.Close()
			_ = server.Serve()
		}
		return
	}
}

func TestSFTPPrivateKeyAgentAndReadOnlyFailure(t *testing.T) {
	_, host, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serverSigner, err := ssh.NewSignerFromKey(host)
	if err != nil {
		t.Fatal(err)
	}
	_, client, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSigner, err := ssh.NewSignerFromKey(client)
	if err != nil {
		t.Fatal(err)
	}

	config := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if ssh.FingerprintSHA256(key) == ssh.FingerprintSHA256(clientSigner.PublicKey()) {
				return nil, nil
			}
			return nil, errors.New("unexpected key")
		},
	}
	config.AddHostKey(serverSigner)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			socket, err := listener.Accept()
			if err != nil {
				return
			}
			go serveSFTPFixture(socket, config, sftp.ReadOnly())
		}
	}()

	folder := t.TempDir()
	privateKey := filepath.Join(folder, "client-key")
	password := rand.Text()
	block, err := ssh.MarshalPrivateKeyWithPassphrase(client, "fixture", []byte(password))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(privateKey, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := Profile{Name: "auth-fixture", Host: "127.0.0.1", User: "test", Port: listener.Addr().(*net.TCPAddr).Port,
		Fingerprint: ssh.FingerprintSHA256(serverSigner.PublicKey()), Auth: "key", KeyFile: privateKey}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	reader, err := Connect(ctx, profile, password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.List(ctx, filepath.ToSlash(folder)); err != nil {
		t.Fatal(err)
	}
	_ = reader.Close()

	socketDir, err := os.MkdirTemp("", "ssh-agent")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(socketDir)
	sock := filepath.Join(socketDir, "s")
	unix, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("local agent transport unavailable: %v", err)
	}
	defer unix.Close()
	defer os.Remove(sock)
	ring := agent.NewKeyring()
	if err := ring.Add(agent.AddedKey{PrivateKey: client}); err != nil {
		t.Fatal(err)
	}
	go func() {
		stream, err := unix.Accept()
		if err == nil {
			defer stream.Close()
			_ = agent.ServeAgent(ring, stream)
		}
	}()
	t.Setenv("SSH_AUTH_SOCK", sock)
	profile.Auth = "agent"
	reader, err = Connect(ctx, profile, "")
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	itemInfo, err := os.Lstat(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(folder, "blocked")
	if _, err := reader.Upload(ctx, fileops.LocalItem{Path: privateKey, Info: itemInfo}, filepath.ToSlash(target)); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("read-only server write error: %v", err)
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination appeared: %v", err)
	}
}
