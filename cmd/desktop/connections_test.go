package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"xfolder/internal/browser"
	"xfolder/internal/remote"
)

func TestDisconnectCancelsPendingStartupConnection(t *testing.T) {
	root := t.TempDir()
	workspace, err := browser.Launch([]string{"--state", filepath.Join(root, "state.json")}, [2]string{root, root})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := listener.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(privateKey, "startup test")
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(root, "identity")
	if err := os.WriteFile(key, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	profile := remote.Profile{Name: "Pending startup", Protocol: "sftp", Host: "127.0.0.1",
		Port: listener.Addr().(*net.TCPAddr).Port, User: "test", Auth: "key", KeyFile: key,
		Fingerprint: "SHA256:" + strings.Repeat("A", 43), AutoStartup: true}
	app := &Browser{workspace: workspace}
	if _, err := workspace.ServerProfiles("save", "", profile); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		view, err := app.ConnectStartupServer()
		if view.Name != "" {
			t.Errorf("cancelled startup published a view: %+v", view)
		}
		result <- err
	}()
	socket, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	app.DisconnectServer()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("startup connection outlived explicit disconnect")
	}
	if _, err := app.activeServer(); err == nil {
		t.Fatal("cancelled startup left an active connection")
	}
}

func TestSavedCredentialCannotBeUsedForADifferentEndpoint(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state.json")
	args, folders := []string{"--state", state}, [2]string{root, root}
	workspace, err := browser.Launch(args, folders)
	if err != nil {
		t.Fatal(err)
	}
	profile := remote.Profile{Name: "Saved", Protocol: "webdav", Host: "127.0.0.1", Port: 443, User: "test",
		AutoStartup: true, OnDemand: true, Credential: strings.Repeat("b", 32)}
	if _, err := workspace.ServerProfiles("save", "", profile); err != nil {
		t.Fatal(err)
	}
	restarted, err := browser.Launch(args, folders)
	if err != nil {
		t.Fatal(err)
	}
	app := &Browser{workspace: restarted}
	persisted, err := app.savedServerProfile(profile.Name)
	if err != nil || persisted == nil || *persisted != profile || !persisted.CanConnectUnattended() {
		t.Fatalf("resumed profile: %+v, %v", persisted, err)
	}
	profile.Host = "changed.example"
	if _, err := app.serverSecret(profile, ""); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("credentials were not rejected for a different host: %v", err)
	}
	if _, err := app.SaveServerProfile(profile.Name, profile, true, ""); err == nil {
		t.Fatal("editing a host unexpectedly retained the saved secret")
	}
}
