package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"xfolder/internal/fileops"
	"xfolder/internal/remote"
)

const serverCredentialService = "local.xfolder.app.server-credentials"

// A reference is valid only for the endpoint and authentication method it was saved for.
func serverCredentialAccount(profile remote.Profile) string {
	fields := []string{profile.Credential, profile.Protocol, profile.Host, strconv.Itoa(profile.Port), profile.User,
		profile.Fingerprint, profile.Auth, profile.KeyFile}
	if profile.PublicKey != "" {
		fields = append(fields, profile.PublicKey)
	}
	data, _ := json.Marshal(fields)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

// Only a path or a parsed public identity may cross the desktop bridge.
func (b *Browser) ChooseSSHKey(public bool) (string, error) {
	options := wailsruntime.OpenDialogOptions{Title: "选择本机私钥", ShowHiddenFiles: true}
	if home, err := os.UserHomeDir(); err == nil {
		dir := filepath.Join(home, ".ssh")
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			options.DefaultDirectory = dir
		}
	}
	if public {
		options.Title = "导入 OpenSSH 公钥"
		options.Filters = []wailsruntime.FileFilter{{DisplayName: "OpenSSH 公钥", Pattern: "*.pub"}}
	}
	name, err := wailsruntime.OpenFileDialog(b.ctx, options)
	if err != nil || name == "" || !public {
		return name, err
	}
	info, err := os.Stat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 65536 {
		return "", errors.New("请选择不超过 64 KiB 的非空公钥文件")
	}
	file, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 65537))
	defer clear(data)
	if err != nil {
		return "", err
	}
	return remote.NormalizePublicKey(string(data))
}

type serverProfileEdit struct {
	ID       string         `json:"id"`
	Previous string         `json:"previous"`
	Profile  remote.Profile `json:"profile"`
}

// Resolve the selected session without activating it. The same name alone is
// insufficient to associate an unsaved session with a stored login.
func (b *Browser) ServerProfileForEdit(id string) (serverProfileEdit, error) {
	var profile remote.Profile
	b.mu.Lock()
	for _, conn := range b.connections {
		if conn.id == id {
			profile = conn.profile
			break
		}
	}
	b.mu.Unlock()
	if profile.Name == "" {
		return serverProfileEdit{}, errors.New("服务器已断开")
	}
	profiles, err := b.workspace.ServerProfiles("list", "", remote.Profile{})
	if err != nil {
		return serverProfileEdit{}, err
	}
	for _, saved := range profiles {
		if connectionIdentity(profile) == connectionIdentity(saved) {
			return serverProfileEdit{ID: id, Previous: saved.Name, Profile: saved}, nil
		}
	}
	profile.Credential = ""
	if !profile.CanConnectUnattended() {
		profile.OnDemand, profile.AutoStartup = false, false
	}
	return serverProfileEdit{ID: id, Profile: profile}, nil
}

func (b *Browser) SaveConnectedServerProfile(edit serverProfileEdit, profile remote.Profile, remember bool, secret string) ([]remote.Profile, error) {
	return b.saveServerProfile(edit.Previous, profile, remember, secret, &edit)
}

func (b *Browser) SaveServerProfile(previous string, profile remote.Profile, remember bool, secret string) ([]remote.Profile, error) {
	return b.saveServerProfile(previous, profile, remember, secret, nil)
}

func (b *Browser) saveServerProfile(previous string, profile remote.Profile, remember bool, secret string, edit *serverProfileEdit) ([]remote.Profile, error) {
	b.settingsMu.Lock()
	defer b.settingsMu.Unlock()
	old, err := b.prepareServerProfile(previous, &profile, remember, secret, edit)
	if err != nil {
		return nil, err
	}
	return b.commitServerProfile(previous, profile, secret, edit, old)
}

// Validate the edit and bind any reused credential before dialing or writing.
func (b *Browser) prepareServerProfile(previous string, profile *remote.Profile, remember bool, secret string, edit *serverProfileEdit) (*remote.Profile, error) {
	key, err := remote.NormalizePublicKey(profile.PublicKey)
	if err != nil {
		return nil, err
	}
	profile.PublicKey = key
	var old *remote.Profile
	if edit != nil {
		current, err := b.ServerProfileForEdit(edit.ID)
		if err != nil {
			return nil, err
		}
		if current != *edit {
			return nil, errors.New("服务器配置已更改，请重新打开编辑页")
		}
		if current.Previous != "" {
			old = &current.Profile
		}
	} else {
		old, err = b.savedServerProfile(previous)
		if err != nil {
			return nil, err
		}
	}
	profile.Credential = ""
	if remember && !profile.CanStoreCredential() {
		return nil, errors.New("this login method does not use an application credential")
	}
	if remember && secret == "" {
		if old == nil || old.Credential == "" {
			return nil, errors.New("请输入要保存的密码或私钥口令。")
		}
		profile.Credential = old.Credential
		if serverCredentialAccount(*profile) != serverCredentialAccount(*old) {
			return nil, errors.New("服务器地址或登录信息已更改，请重新输入密码或私钥口令。")
		}
	}
	newCredential := remember && secret != ""
	if newCredential {
		if err := fileops.ValidateArchivePassword(secret); err != nil {
			return nil, errors.New("server credential is too long or contains unsupported characters")
		}
		var id [16]byte
		rand.Read(id[:])
		profile.Credential = hex.EncodeToString(id[:])
	}
	profile.Name = strings.TrimSpace(profile.Name)
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	return old, nil
}

// Caller holds settingsMu. A non-nil list means the write succeeded even if
// removing the previous credential subsequently failed.
func (b *Browser) commitServerProfile(previous string, profile remote.Profile, secret string, edit *serverProfileEdit, old *remote.Profile) ([]remote.Profile, error) {
	newCredential := profile.Credential != "" && secret != ""
	if newCredential {
		if err := addCredential(serverCredentialService, serverCredentialAccount(profile), secret); err != nil {
			return nil, fmt.Errorf("could not save the server credential: %w", err)
		}
	}
	profiles, err := b.workspace.UpdateServerProfiles("save", previous, profile, old)
	if err != nil {
		if newCredential {
			err = errors.Join(err, deleteCredential(serverCredentialService, serverCredentialAccount(profile)))
		}
		return nil, err
	}
	b.supersedeServerStartup()
	if edit != nil {
		// Only the display name may change on a live session. An updated
		// endpoint appears separately until the user explicitly connects.
		renamed := edit.Profile
		renamed.Name = profile.Name
		if connectionIdentity(renamed) == connectionIdentity(profile) {
			b.mu.Lock()
			for _, conn := range b.connections {
				if conn.id == edit.ID || old != nil && connectionIdentity(conn.profile) == connectionIdentity(*old) {
					conn.profile.Name = profile.Name
				}
			}
			b.mu.Unlock()
		}
	}
	if old != nil && old.Credential != profile.Credential {
		return profiles, forgetServerCredential(old)
	}
	return profiles, nil
}

func (b *Browser) savedServerProfile(name string) (*remote.Profile, error) {
	if name == "" {
		return nil, nil
	}
	profiles, err := b.workspace.ServerProfiles("list", "", remote.Profile{})
	if err != nil {
		return nil, err
	}
	for _, profile := range profiles {
		if profile.Name == name {
			return &profile, nil
		}
	}
	return nil, errors.New("the saved server profile was removed")
}

func forgetServerCredential(profile *remote.Profile) error {
	if profile == nil || profile.Credential == "" {
		return nil
	}
	err := deleteCredential(serverCredentialService, serverCredentialAccount(*profile))
	if err != nil && !errors.Is(err, errArchivePasswordMissing) {
		return fmt.Errorf("profile was updated but its previous system credential could not be removed: %w", err)
	}
	return nil
}

func (b *Browser) serverSecret(profile remote.Profile, password string) (string, error) {
	if password != "" || profile.Credential == "" {
		return password, nil
	}
	saved, err := b.savedServerProfile(profile.Name)
	if err != nil {
		return "", err
	}
	account := serverCredentialAccount(profile)
	if saved == nil || serverCredentialAccount(*saved) != account {
		return "", errors.New("当前连接与已保存的配置不一致，请重新输入密码或私钥口令。")
	}
	password, err = readCredential(serverCredentialService, account)
	if err != nil {
		return "", fmt.Errorf("could not read the saved server credential: %w", err)
	}
	return password, nil
}
