package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"xfolder/internal/browser"
	"xfolder/internal/fileops"
	"xfolder/internal/remote"
)

type testFileSession struct {
	remote.FileSession
	closed int
	err    error
	onList func()
}

func (s *testFileSession) Close() error { s.closed++; return nil }
func (s *testFileSession) List(_ context.Context, path string) (remote.Directory, error) {
	if s.onList != nil {
		s.onList()
	}
	return remote.Directory{Path: path}, s.err
}

func openTestServer(t *testing.T, b *Browser, session *testFileSession, host string) string {
	t.Helper()
	view, err := b.registerServer(t.Context(), b.supersedeServerStartup(), remote.Profile{Name: "same", Host: host}, session, remote.Directory{Path: "/"})
	if err != nil || view.ID == "" {
		t.Fatalf("register: %v %v", view, err)
	}
	return view.ID
}

func TestSwitchConnectedServers(t *testing.T) {
	b := new(Browser)
	defer b.closeServers()
	first, second := new(testFileSession), new(testFileSession)
	a := openTestServer(t, b, first, "a")
	if _, err := b.ListServer("/project"); err != nil {
		t.Fatal(err)
	}
	b.remote.external = &externalServerEdit{session: first, draft: "local-copy"}
	other := openTestServer(t, b, second, "b")
	if b.KeepExternalServerDraft() != "" {
		t.Fatal("draft crossed servers")
	}
	servers := b.ConnectedServers()
	if len(servers) != 2 || servers[0].ID != a || servers[0].Active || servers[0].Path != "/project" || servers[1].ID != other || !servers[1].Active || first.closed != 0 {
		t.Fatalf("unexpected connections: %+v", servers)
	}
	first.err = errors.New("unavailable")
	if _, err := b.SelectServer(a); err == nil {
		t.Fatal("failed listing should not activate the server")
	}
	if current, _ := b.activeServer(); current != second {
		t.Fatal("failed switch changed destination")
	}
	first.err = nil
	view, err := b.SelectServer(a)
	if err != nil || view.ID != a || view.Directory.Path != "/project" || !view.HasDraft || b.KeepExternalServerDraft() != "local-copy" {
		t.Fatalf("restore: %+v %v", view, err)
	}
	b.DisconnectServer(other)
	if current, _ := b.activeServer(); current != first || first.closed != 0 || second.closed != 1 {
		t.Fatal("wrong session closed")
	}
	if _, err := b.SelectServer(other); err == nil {
		t.Fatal("switched to a closed session")
	}
	b.closeServers()
	if len(b.ConnectedServers()) != 0 || first.closed != 1 || second.closed != 1 {
		t.Fatal("shutdown did not close exactly once")
	}
}

func TestServerSelectionSuperseded(t *testing.T) {
	b := new(Browser)
	defer b.closeServers()
	first, second := new(testFileSession), new(testFileSession)
	a := openTestServer(t, b, first, "a")
	other := openTestServer(t, b, second, "b")
	first.onList = func() {
		b.DisconnectServer(a)
	}
	if _, err := b.SelectServer(a); !errors.Is(err, context.Canceled) {
		t.Fatal("late listing accepted")
	}
	b.remote.external = &externalServerEdit{session: second, draft: "offline-copy"}
	if draft := b.DisconnectServer(other); draft != "offline-copy" {
		t.Fatal("disconnect lost draft path")
	}
	if _, err := b.activeServer(); err == nil {
		t.Fatal("active server after disconnect")
	}
}

func TestSavedServerPanel(t *testing.T) {
	dir := t.TempDir()
	w, err := browser.Launch([]string{"--state", filepath.Join(dir, "state.json")}, [2]string{dir, dir})
	if err != nil {
		t.Fatal(err)
	}
	b := &Browser{workspace: w}
	defer b.closeServers()
	profile := remote.Profile{Protocol: "webdav", Name: "team", Host: "example.invalid", Port: 443, User: "dev", Auth: "password"}
	if _, err := b.SaveServerProfile("", profile, false, ""); err != nil {
		t.Fatal(err)
	}
	check := func(live int, connected bool) {
		t.Helper()
		panel, err := b.ServerPanel()
		if err != nil || len(panel.Connected) != live || len(panel.Saved) != 1 || panel.Saved[0].Connected != connected {
			t.Fatalf("unexpected panel: %+v %v", panel, err)
		}
	}
	check(0, false)
	other := profile
	other.User = "other"
	if _, err := b.registerServer(t.Context(), b.supersedeServerStartup(), other, new(testFileSession), remote.Directory{Path: "/other"}); err != nil {
		t.Fatal(err)
	}
	check(1, false)
	current := profile
	current.Icon = "folder"
	view, err := b.registerServer(t.Context(), b.supersedeServerStartup(), current, new(testFileSession), remote.Directory{Path: "/docs"})
	if err != nil {
		t.Fatal(err)
	}
	check(2, true)
	reused, err := b.ConnectSavedServer(profile)
	if err != nil || reused.ID != view.ID || reused.Directory.Path != "/docs" {
		t.Fatalf("did not reuse live session: %+v %v", reused, err)
	}
	b.DisconnectServer(view.ID)
	check(1, false)
	if _, err := b.ConnectSavedServer(other); err == nil {
		t.Fatal("accepted a stale saved profile")
	}
}

func TestConnectedProfileEdit(t *testing.T) {
	dir := t.TempDir()
	w, err := browser.Launch([]string{"--state", filepath.Join(dir, "state.json")}, [2]string{dir, dir})
	if err != nil {
		t.Fatal(err)
	}
	b := &Browser{workspace: w}
	defer b.closeServers()
	profile := remote.Profile{Protocol: "webdav", Name: "team", Host: "example.invalid", Port: 443, User: "dev", Auth: "password"}
	if _, err := b.SaveServerProfile("", profile, false, ""); err != nil {
		t.Fatal(err)
	}
	first, second := new(testFileSession), new(testFileSession)
	a, err := b.registerServer(t.Context(), b.supersedeServerStartup(), profile, first, remote.Directory{Path: "/docs"})
	if err != nil {
		t.Fatal(err)
	}
	other := profile
	other.User = "tester"
	c, err := b.registerServer(t.Context(), b.supersedeServerStartup(), other, second, remote.Directory{Path: "/test"})
	if err != nil {
		t.Fatal(err)
	}
	b.remote.external = &externalServerEdit{session: second, draft: "local-copy"}
	temp, err := b.ServerProfileForEdit(c.ID)
	if err != nil || temp.Previous != "" || temp.Profile != other {
		t.Fatalf("temporary session matched another account: %+v %v", temp, err)
	}
	if _, err := b.SaveConnectedServerProfile(temp, other, false, ""); err == nil {
		t.Fatal("overwrote a saved profile with the same name")
	}
	edit, err := b.ServerProfileForEdit(a.ID)
	if err != nil || edit.Previous != profile.Name || edit.Profile != profile {
		t.Fatalf("wrong edit target: %+v %v", edit, err)
	}
	profile.Name, profile.Start = "renamed", "/next"
	if _, err := b.SaveConnectedServerProfile(edit, profile, false, ""); err != nil {
		t.Fatal(err)
	}
	panel, err := b.ServerPanel()
	if err != nil || len(panel.Saved) != 1 || !panel.Saved[0].Connected || len(panel.Connected) != 2 ||
		panel.Connected[0].Name != profile.Name || panel.Connected[0].Path != "/docs" || !panel.Connected[1].Active ||
		panel.Connected[1].Name != other.Name || b.KeepExternalServerDraft() != "local-copy" {
		t.Fatalf("editing changed the live sessions: %+v %v", panel, err)
	}
	edit, err = b.ServerProfileForEdit(a.ID)
	if err != nil || edit.Profile != profile {
		t.Fatalf("did not load updated profile: %+v %v", edit, err)
	}
	profile.Host = "next.invalid"
	if _, err := b.SaveConnectedServerProfile(edit, profile, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SaveConnectedServerProfile(edit, edit.Profile, false, ""); err == nil {
		t.Fatal("accepted a stale edit")
	}
	panel, err = b.ServerPanel()
	if err != nil || panel.Saved[0].Connected || panel.Saved[0].Profile.Host != profile.Host ||
		panel.Connected[0].Host != edit.Profile.Host || first.closed != 0 || second.closed != 0 {
		t.Fatalf("live endpoint changed: %+v %v", panel, err)
	}
	other.Name = "test"
	if _, err := b.SaveConnectedServerProfile(temp, other, false, ""); err != nil {
		t.Fatal(err)
	}
	b.DisconnectServer(c.ID)
	if _, err := b.ServerProfileForEdit(c.ID); err == nil {
		t.Fatal("opened an editor for a disconnected session")
	}
}

func TestSaveAndReconnectServer(t *testing.T) {
	dir := t.TempDir()
	w, err := browser.Launch([]string{"--state", filepath.Join(dir, "state.json")}, [2]string{dir, dir})
	if err != nil {
		t.Fatal(err)
	}
	b := &Browser{workspace: w}
	defer b.closeServers()
	p := remote.Profile{Protocol: "webdav", Name: "team", Host: "one.invalid", Port: 443, User: "dev", Auth: "password"}
	if _, err := b.SaveServerProfile("", p, false, ""); err != nil {
		t.Fatal(err)
	}
	first, second := new(testFileSession), new(testFileSession)
	view, err := b.registerServer(t.Context(), b.supersedeServerStartup(), p, first, remote.Directory{Path: "/docs"})
	if err != nil {
		t.Fatal(err)
	}
	b.remote.external = &externalServerEdit{session: first, draft: "local-copy"}
	otherID := openTestServer(t, b, second, "other.invalid")
	edit, err := b.ServerProfileForEdit(view.ID)
	if err != nil {
		t.Fatal(err)
	}
	next := p
	next.Name, next.Host, next.Start = "renamed", "two.invalid", "/project"
	checkOriginal := func() {
		t.Helper()
		panel, err := b.ServerPanel()
		if err != nil || len(panel.Saved) != 1 || panel.Saved[0].Profile != p || len(panel.Connected) != 2 ||
			panel.Connected[0].ID != view.ID || panel.Connected[0].Path != "/docs" ||
			!panel.Connected[1].Active || first.closed != 0 || second.closed != 0 {
			t.Fatalf("original state changed: %+v %v", panel, err)
		}
	}
	failure := errors.New("directory inaccessible")
	_, err = b.saveAndReconnectServer(edit, next, false, "once", func(context.Context, remote.Profile, string) (remote.FileSession, remote.Directory, error) {
		return nil, remote.Directory{}, failure
	})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	checkOriginal()
	cancelled := new(testFileSession)
	_, err = b.saveAndReconnectServer(edit, next, false, "once", func(context.Context, remote.Profile, string) (remote.FileSession, remote.Directory, error) {
		b.CancelOperation()
		return cancelled, remote.Directory{}, nil
	})
	if !errors.Is(err, context.Canceled) || cancelled.closed != 1 {
		t.Fatalf("cancel did not close the new session: %v", err)
	}
	checkOriginal()
	replacement := new(testFileSession)
	result, err := b.saveAndReconnectServer(edit, next, false, "once", func(_ context.Context, profile remote.Profile, secret string) (remote.FileSession, remote.Directory, error) {
		checkOriginal()
		if profile != next || secret != "once" {
			t.Fatal("incorrect reconnect parameters")
		}
		return replacement, remote.Directory{Path: profile.Start}, nil
	})
	if err != nil || result.View.ID == view.ID || result.View.Directory.Path != next.Start || result.Draft != "local-copy" ||
		result.View.HasDraft || len(result.Profiles) != 1 || result.Profiles[0] != next {
		t.Fatalf("unexpected reconnect result: %+v %v", result, err)
	}
	panel, err := b.ServerPanel()
	if err != nil || len(panel.Connected) != 2 || !panel.Connected[0].Active || panel.Connected[0].ID != result.View.ID ||
		panel.Connected[1].ID != otherID || !panel.Saved[0].Connected || first.closed != 1 || second.closed != 0 || replacement.closed != 0 {
		t.Fatalf("wrong session replaced: %+v %v", panel, err)
	}
	if _, err := b.SaveAndReconnectServer(edit, next, false, ""); err == nil {
		t.Fatal("reused stale edit")
	}
}

type pausedUpload struct {
	testFileSession
	started chan string
}

func (s *pausedUpload) Upload(ctx context.Context, item fileops.LocalItem, destination string, progress func(int64)) (string, error) {
	progress(1)
	s.started <- destination
	<-ctx.Done()
	return "", ctx.Err()
}

func TestBackgroundUploadDoesNotOwnForeground(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "example.txt")
	if err := os.WriteFile(file, []byte("example"), 0600); err != nil {
		t.Fatal(err)
	}
	w, err := browser.Launch([]string{"--state", filepath.Join(t.TempDir(), "state.json")}, [2]string{dir, dir})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := w.Navigate(0, browser.View, "")
	if err != nil {
		t.Fatal(err)
	}
	b := &Browser{workspace: w}
	defer b.closeServers()
	other := openTestServer(t, b, new(testFileSession), "other")
	session := &pausedUpload{started: make(chan string, 1)}
	v, err := b.registerServer(t.Context(), b.supersedeServerStartup(), remote.Profile{Name: "original"}, session, remote.Directory{Path: "/target"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.UploadServerFile("stale", other, "/target", 0, snapshot.Revision, 0, true); err == nil {
		t.Fatal("stale destination")
	}
	done := make(chan error, 1)
	go func() {
		_, err := b.UploadServerFile("task", v.ID, "/target", 0, snapshot.Revision, 0, true)
		done <- err
	}()
	select {
	case path := <-session.started:
		if path != "/target/example.txt" {
			t.Fatal(path)
		}
	case err := <-done:
		t.Fatalf("upload failed to start: %v", err)
	}
	if b.CancelOperation() || b.CancelServerUpload("wrong") {
		t.Fatal("cancel crossed tasks")
	}
	if _, err := b.ListServer("/another"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SelectServer(other); err != nil {
		t.Fatal(err)
	}
	if !b.CancelServerUpload("task") || !errors.Is(<-done, context.Canceled) {
		t.Fatal("upload not cancelled")
	}
	if b.CancelServerUpload("task") || session.closed != 0 || b.remote.id != other {
		t.Fatal("wrong active connection")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("cancelled move lost original", err)
	}
}

func TestManualServerPersistence(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	launch := func() *Browser {
		w, err := browser.Launch([]string{"--state", state}, [2]string{dir, dir})
		if err != nil {
			t.Fatal(err)
		}
		b := &Browser{workspace: w}
		t.Cleanup(b.closeServers)
		return b
	}
	b := launch()
	p := remote.Profile{Protocol: "sftp", Name: "team", Host: "example.invalid", Port: 22, User: "dev", Auth: "password",
		Fingerprint: "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", Start: "/project"}
	var blank remote.Profile
	_, err := b.connectAndSaveServer(blank, p, true, "wrong", func(context.Context, remote.Profile, string) (remote.FileSession, remote.Directory, error) {
		return nil, remote.Directory{}, errors.New("login failed")
	})
	panel, panelErr := b.ServerPanel()
	if err == nil || panelErr != nil || len(panel.Saved) != 0 || len(panel.Connected) != 0 {
		t.Fatalf("failed login persisted: %+v %v %v", panel, err, panelErr)
	}
	cancelled := new(testFileSession)
	_, err = b.connectAndSaveServer(blank, p, false, "once", func(context.Context, remote.Profile, string) (remote.FileSession, remote.Directory, error) {
		b.CancelOperation()
		return cancelled, remote.Directory{Path: "/"}, nil
	})
	panel, panelErr = b.ServerPanel()
	if !errors.Is(err, context.Canceled) || cancelled.closed != 1 || panelErr != nil || len(panel.Saved) != 0 || len(panel.Connected) != 0 {
		t.Fatalf("cancelled login persisted: %+v %v %v", panel, err, panelErr)
	}
	open := func(_ context.Context, login remote.Profile, secret string) (remote.FileSession, remote.Directory, error) {
		if err := login.Validate(); err != nil || secret == "" || login.AutoStartup || login.OnDemand {
			t.Fatalf("unexpected login: %+v %v", login, err)
		}
		return new(testFileSession), remote.Directory{Path: login.Start}, nil
	}
	result, err := b.connectAndSaveServer(blank, p, false, "one-time-secret", open)
	if err != nil || result.Warning != "" || len(result.Profiles) != 1 || result.Profiles[0] != p {
		t.Fatalf("new connection: %+v %v", result, err)
	}
	panel, err = b.ServerPanel()
	if err != nil || len(panel.Saved) != 1 || !panel.Saved[0].Connected || len(panel.Connected) != 1 {
		t.Fatalf("active server: %+v %v", panel, err)
	}
	b.DisconnectServer(result.View.ID)
	data, err := os.ReadFile(state)
	if err != nil || strings.Contains(string(data), "one-time-secret") {
		t.Fatal("missing state or plaintext credential", err)
	}
	b = launch()
	panel, err = b.ServerPanel()
	if err != nil || len(panel.Connected) != 0 || len(panel.Saved) != 1 || panel.Saved[0].Connected || panel.Saved[0].Profile != p {
		t.Fatalf("after restart: %+v %v", panel, err)
	}
	next := p
	next.Start = "/temporary"
	result, err = b.connectAndSaveServer(p, next, false, "once", open)
	if err != nil || result.Warning != "" {
		t.Fatalf("repeat: %+v %v", result, err)
	}
	next.Host = "other.invalid"
	result, err = b.connectAndSaveServer(blank, next, false, "once", open)
	panel, panelErr = b.ServerPanel()
	if err != nil || result.Warning == "" || panelErr != nil || len(panel.Connected) != 2 || len(panel.Saved) != 1 || panel.Saved[0].Profile != p {
		t.Fatalf("name conflict: %+v %+v %v %v", result, panel, err, panelErr)
	}
	// Reject the credential before hitting the OS keychain. The non-secret
	// profile should survive without enabling unattended login.
	next.Name = "other"
	next.AutoStartup, next.OnDemand = true, true
	result, err = b.connectAndSaveServer(blank, next, true, strings.Repeat("x", 1025), open)
	next.AutoStartup, next.OnDemand = false, false
	if err != nil || result.Warning == "" || len(result.Profiles) != 2 || result.Profiles[1] != next {
		t.Fatalf("credential fallback: %+v %v", result, err)
	}
}
