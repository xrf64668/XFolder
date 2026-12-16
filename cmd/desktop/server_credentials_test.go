package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"xfolder/internal/browser"
	"xfolder/internal/remote"
)

func TestSavedPublicIdentity(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	open := func() *Browser {
		w, err := browser.Launch([]string{"--state", state}, [2]string{dir, dir})
		if err != nil {
			t.Fatal(err)
		}
		return &Browser{workspace: w}
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	p := remote.Profile{Protocol: "sftp", Name: "test", Host: "example.invalid", Port: 22,
		User: "tester", Auth: "key", KeyFile: filepath.Join(dir, "id_ed25519"),
		PublicKey: text + " comment-to-drop", Fingerprint: ssh.FingerprintSHA256(key)}
	b := open()
	if _, err := b.SaveServerProfile("", p, false, "unsaved-passphrase"); err != nil {
		t.Fatal(err)
	}
	saved, err := open().savedServerProfile(p.Name)
	if err != nil || saved == nil || saved.PublicKey != text || saved.KeyFile != p.KeyFile {
		t.Fatalf("saved profile did not round trip: %v", err)
	}
	p.PublicKey = "-----BEGIN OPENSSH PRIVATE KEY-----"
	if _, err := b.SaveServerProfile(p.Name, p, false, ""); err == nil {
		t.Fatal("accepted private key in public field")
	}
	data, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"comment-to-drop", "unsaved-passphrase", "PRIVATE KEY"} {
		if strings.Contains(string(data), forbidden) {
			t.Fatal("unexpected profile content")
		}
	}
	before := serverCredentialAccount(*saved)
	saved.PublicKey = ""
	if before == serverCredentialAccount(*saved) {
		t.Fatal("credential reference did not bind the public identity")
	}
}
