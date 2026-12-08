package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"xfolder/internal/fileops"
	"xfolder/internal/remote"
)

const serverCredentialService = "local.xfolder.app.server-credentials"

// A reference is valid only for the endpoint and authentication method it was saved for.
func serverCredentialAccount(profile remote.Profile) string {
	data, _ := json.Marshal([]string{profile.Credential, profile.Protocol, profile.Host, strconv.Itoa(profile.Port), profile.User,
		profile.Fingerprint, profile.Auth, profile.KeyFile})
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func (b *Browser) SaveServerProfile(previous string, profile remote.Profile, remember bool, secret string) ([]remote.Profile, error) {
	b.settingsMu.Lock()
	defer b.settingsMu.Unlock()
	old, err := b.savedServerProfile(previous)
	if err != nil {
		return nil, err
	}
	profile.Credential = ""
	if remember && !profile.CanStoreCredential() {
		return nil, errors.New("this login method does not use an application credential")
	}
	if remember && secret == "" {
		if old == nil || old.Credential == "" {
			return nil, errors.New("enter the password or private key passphrase to save")
		}
		profile.Credential = old.Credential
		if serverCredentialAccount(profile) != serverCredentialAccount(*old) {
			return nil, errors.New("enter the credential again after changing the server address or login")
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
		return "", errors.New("the saved server credential does not match this connection")
	}
	password, err = readCredential(serverCredentialService, account)
	if err != nil {
		return "", fmt.Errorf("could not read the saved server credential: %w", err)
	}
	return password, nil
}
