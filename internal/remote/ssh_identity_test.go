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
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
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
			go serveTestSFTP(socket, cfg)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	p := Profile{Name: "test", User: "tester", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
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

func serveTestSFTP(socket net.Conn, cfg *ssh.ServerConfig) {
	defer socket.Close()
	_ = socket.SetDeadline(time.Now().Add(10 * time.Second))
	conn, channels, requests, err := ssh.NewServerConn(socket, cfg)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(requests)
	channel, ok := <-channels
	if !ok || channel.ChannelType() != "session" {
		return
	}
	stream, reqs, err := channel.Accept()
	if err != nil {
		return
	}
	defer stream.Close()
	req, ok := <-reqs
	if !ok || req.Type != "subsystem" {
		return
	}
	_ = req.Reply(true, nil)
	if server, err := sftp.NewServer(stream, sftp.ReadOnly()); err == nil {
		defer server.Close()
		_ = server.Serve()
	}
}
