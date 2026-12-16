package remote

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func publicKeyText(key ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

// NormalizePublicKey drops comments before the public identity is saved.
func NormalizePublicKey(text string) (string, error) {
	if text == "" {
		return "", nil
	}
	text = strings.TrimSpace(text)
	invalid := errors.New("请导入或粘贴一行 OpenSSH 公钥（.pub），请勿粘贴私钥")
	if len(text) > 64<<10 || strings.ContainsAny(text, "\r\n") || strings.Contains(text, "PRIVATE KEY-----") {
		return "", invalid
	}
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(text))
	if err != nil || len(options) != 0 || len(rest) != 0 {
		return "", invalid
	}
	return publicKeyText(key), nil
}

func agentSigners(client agent.Agent, publicKey string) ([]ssh.Signer, error) {
	signers, err := client.Signers()
	if err != nil || publicKey == "" {
		return signers, err
	}
	for _, signer := range signers {
		if publicKeyText(signer.PublicKey()) == publicKey {
			return []ssh.Signer{signer}, nil
		}
	}
	return nil, errors.New("SSH Agent 中未找到与指定公钥匹配的密钥")
}

func dialSSH(ctx context.Context, host string, port int) (net.Conn, string, error) {
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if host == "" || strings.ContainsAny(host, "[]\\/ @\t\r\n") || port < 1 || port > 65535 {
		return nil, "", errors.New("请输入有效的 SSH 主机和端口")
	}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := net.Dialer{Timeout: 15 * time.Second}
	socket, err := dialer.DialContext(ctx, "tcp", address)
	return socket, address, err
}

// SFTPHostFingerprint stops at key exchange. No username or authentication
// material is supplied. The real session independently checks the approved key.
func SFTPHostFingerprint(ctx context.Context, host string, port int) (string, error) {
	socket, address, err := dialSSH(ctx, host, port)
	if err != nil {
		return "", err
	}
	defer socket.Close()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	_ = socket.SetDeadline(time.Now().Add(20 * time.Second))
	done := errors.New("host key received")
	var fingerprint string
	cfg := &ssh.ClientConfig{HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fingerprint = ssh.FingerprintSHA256(key)
		return done
	}}
	_, _, _, err = ssh.NewClientConn(socket, address, cfg)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if !errors.Is(err, done) {
		return "", err
	}
	return fingerprint, nil
}
