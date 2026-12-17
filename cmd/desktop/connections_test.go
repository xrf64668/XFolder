package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"xfolder/internal/browser"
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
