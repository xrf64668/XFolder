package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"

	"xfolder/internal/fileops"
)

const (
	secretBus              = "org.freedesktop.secrets"
	secretService          = "org.freedesktop.Secret.Service"
	secretCollection       = "org.freedesktop.Secret.Collection"
	secretItem             = "org.freedesktop.Secret.Item"
	secretPrompt           = "org.freedesktop.Secret.Prompt"
	secretRoot             = dbus.ObjectPath("/org/freedesktop/secrets")
	noSecretObject         = dbus.ObjectPath("/")
	archiveCollectionLabel = "XFolder Archive Passwords"
)

type archiveSecretService struct {
	conn   *dbus.Conn
	ctx    context.Context
	cancel context.CancelFunc
}

type archiveSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

func openArchiveSecretService() (*archiveSecretService, error) {
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	for _, endpoint := range strings.Split(address, ";") {
		if !strings.HasPrefix(endpoint, "unix:") {
			return nil, errArchivePasswordStoreUnavailable
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	conn, err := dbus.Connect(address, dbus.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, errArchivePasswordStoreUnavailable
	}
	return &archiveSecretService{conn: conn, ctx: ctx, cancel: cancel}, nil
}

func (s *archiveSecretService) close() {
	s.conn.Close()
	s.cancel()
}

func (s *archiveSecretService) call(path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	return s.conn.Object(secretBus, path).CallWithContext(s.ctx, method, 0, args...)
}

func (s *archiveSecretService) search(attributes map[string]string) (unlocked, locked []dbus.ObjectPath, err error) {
	err = s.call(secretRoot, secretService+".SearchItems", attributes).Store(&unlocked, &locked)
	var busError dbus.Error
	if errors.As(err, &busError) && (busError.Name == "org.freedesktop.DBus.Error.ServiceUnknown" || busError.Name == "org.freedesktop.DBus.Error.NameHasNoOwner") {
		err = errArchivePasswordStoreUnavailable
	}
	return
}

func archiveSecretAttributes(service, name string) map[string]string {
	return map[string]string{"service": service, "account": name}
}

func archivePasswordNames(unlock bool) ([]string, bool, error) {
	s, err := openArchiveSecretService()
	if err != nil {
		return nil, false, err
	}
	defer s.close()
	attributes := map[string]string{"service": archivePasswordService}
	unlocked, locked, err := s.search(attributes)
	if err != nil {
		return nil, false, err
	}
	if unlock && len(locked) > 0 {
		if err := s.unlock(locked...); err != nil {
			return nil, true, err
		}
		unlocked, locked, err = s.search(attributes)
		if err != nil {
			return nil, false, err
		}
	}
	names := make(map[string]bool)
	for _, item := range unlocked {
		var value dbus.Variant
		if err := s.call(item, "org.freedesktop.DBus.Properties.Get", secretItem, "Attributes").Store(&value); err != nil {
			return nil, false, err
		}
		attrs, ok := value.Value().(map[string]string)
		if !ok {
			return nil, false, errors.New("Secret Service returned invalid archive password attributes")
		}
		name := attrs["account"]
		if normalized, err := normalizeArchivePasswordName(name); err == nil && normalized == name {
			names[name] = true
		}
	}
	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	return result, len(locked) > 0, nil
}

func (s *archiveSecretService) find(service, name string) (dbus.ObjectPath, error) {
	unlocked, locked, err := s.search(archiveSecretAttributes(service, name))
	if err != nil {
		return noSecretObject, err
	}
	switch len(unlocked) + len(locked) {
	case 0:
		return noSecretObject, errArchivePasswordMissing
	case 1:
		if len(unlocked) == 1 {
			return unlocked[0], nil
		}
		return locked[0], s.unlock(locked[0])
	default:
		return noSecretObject, errArchivePasswordExists
	}
}

func (s *archiveSecretService) session() (dbus.ObjectPath, error) {
	var reply dbus.Variant
	var session dbus.ObjectPath
	err := s.call(secretRoot, secretService+".OpenSession", "plain", dbus.MakeVariant("")).Store(&reply, &session)
	return session, err
}

func (s *archiveSecretService) unlock(paths ...dbus.ObjectPath) error {
	var unlocked []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := s.call(secretRoot, secretService+".Unlock", paths).Store(&unlocked, &prompt); err != nil {
		return err
	}
	_, err := s.waitPrompt(prompt)
	return err
}

func (s *archiveSecretService) waitPrompt(prompt dbus.ObjectPath) (dbus.Variant, error) {
	if prompt == noSecretObject {
		return dbus.Variant{}, nil
	}
	matches := []dbus.MatchOption{dbus.WithMatchSender(secretBus), dbus.WithMatchObjectPath(prompt), dbus.WithMatchInterface(secretPrompt), dbus.WithMatchMember("Completed")}
	signals := make(chan *dbus.Signal, 4)
	s.conn.Signal(signals)
	defer s.conn.RemoveSignal(signals)
	if err := s.conn.AddMatchSignalContext(s.ctx, matches...); err != nil {
		return dbus.Variant{}, err
	}
	if err := s.call(prompt, secretPrompt+".Prompt", "").Err; err != nil {
		return dbus.Variant{}, err
	}
	for {
		select {
		case <-s.ctx.Done():
			return dbus.Variant{}, s.ctx.Err()
		case signal, ok := <-signals:
			if !ok {
				return dbus.Variant{}, errArchivePasswordStoreUnavailable
			}
			if signal.Path != prompt || signal.Name != secretPrompt+".Completed" {
				continue
			}
			var dismissed bool
			var value dbus.Variant
			if err := dbus.Store(signal.Body, &dismissed, &value); err != nil {
				return dbus.Variant{}, err
			}
			if dismissed {
				return dbus.Variant{}, errors.New("system credential access was cancelled")
			}
			return value, nil
		}
	}
}

func (s *archiveSecretService) collection() (dbus.ObjectPath, error) {
	var collection dbus.ObjectPath
	if err := s.call(secretRoot, secretService+".ReadAlias", "default").Store(&collection); err != nil {
		return noSecretObject, err
	}
	if collection != noSecretObject {
		return collection, s.unlock(collection)
	}
	var stored dbus.Variant
	if err := s.call(secretRoot, "org.freedesktop.DBus.Properties.Get", secretService, "Collections").Store(&stored); err != nil {
		return noSecretObject, err
	}
	collections, ok := stored.Value().([]dbus.ObjectPath)
	if !ok {
		return noSecretObject, errors.New("Secret Service returned invalid credential collections")
	}
	for _, path := range collections {
		var label dbus.Variant
		if err := s.call(path, "org.freedesktop.DBus.Properties.Get", secretCollection, "Label").Store(&label); err != nil {
			return noSecretObject, err
		}
		if label.Value() == archiveCollectionLabel {
			return path, s.unlock(path)
		}
	}
	var prompt dbus.ObjectPath
	properties := map[string]dbus.Variant{secretCollection + ".Label": dbus.MakeVariant(archiveCollectionLabel)}
	if err := s.call(secretRoot, secretService+".CreateCollection", properties, "").Store(&collection, &prompt); err != nil {
		return noSecretObject, err
	}
	value, err := s.waitPrompt(prompt)
	if err != nil {
		return noSecretObject, err
	}
	if prompt != noSecretObject {
		collection, _ = value.Value().(dbus.ObjectPath)
	}
	if collection == "" || collection == noSecretObject {
		return noSecretObject, errors.New("Secret Service did not create a credential collection")
	}
	return collection, nil
}

func readCredential(service, name string) (string, error) {
	s, err := openArchiveSecretService()
	if err != nil {
		return "", err
	}
	defer s.close()
	item, err := s.find(service, name)
	if err != nil {
		return "", err
	}
	session, err := s.session()
	if err != nil {
		return "", err
	}
	var secret archiveSecret
	if err := s.call(item, secretItem+".GetSecret", session).Store(&secret); err != nil {
		return "", err
	}
	defer clear(secret.Value)
	password := string(secret.Value)
	if password == "" || !utf8.ValidString(password) || fileops.ValidateArchivePassword(password) != nil {
		return "", errors.New("the saved archive password is invalid")
	}
	return password, nil
}

func addCredential(service, name, password string) error {
	s, err := openArchiveSecretService()
	if err != nil {
		return err
	}
	defer s.close()
	var owner uint32
	err = s.conn.BusObject().CallWithContext(s.ctx, "org.freedesktop.DBus.RequestName", 0, "dev.xfolder.ArchivePasswords", uint32(dbus.NameFlagDoNotQueue)).Store(&owner)
	if err != nil {
		return err
	}
	if owner != uint32(dbus.RequestNameReplyPrimaryOwner) {
		return errors.New("another archive password update is running")
	}
	attrs := archiveSecretAttributes(service, name)
	unlocked, locked, err := s.search(attrs)
	if err != nil {
		return err
	}
	if len(unlocked)+len(locked) != 0 {
		return errArchivePasswordExists
	}
	collection, err := s.collection()
	if err != nil {
		return err
	}
	session, err := s.session()
	if err != nil {
		return err
	}
	label := "XFolder Server Credential"
	if service == archivePasswordService {
		label = "XFolder Archive: " + name
	}
	properties := map[string]dbus.Variant{
		secretItem + ".Label":      dbus.MakeVariant(label),
		secretItem + ".Attributes": dbus.MakeVariant(attrs),
	}
	secret := archiveSecret{Session: session, Value: []byte(password), ContentType: "text/plain; charset=utf-8"}
	defer clear(secret.Value)
	var item, prompt dbus.ObjectPath
	if err := s.call(collection, secretCollection+".CreateItem", properties, secret, false).Store(&item, &prompt); err != nil {
		return err
	}
	value, err := s.waitPrompt(prompt)
	if err != nil {
		return err
	}
	if prompt != noSecretObject {
		item, _ = value.Value().(dbus.ObjectPath)
	}
	if item == "" || item == noSecretObject {
		return errors.New("Secret Service did not save the archive password")
	}
	return nil
}

func deleteCredential(service, name string) error {
	s, err := openArchiveSecretService()
	if err != nil {
		return err
	}
	defer s.close()
	item, err := s.find(service, name)
	if err != nil {
		return err
	}
	var prompt dbus.ObjectPath
	if err := s.call(item, secretItem+".Delete").Store(&prompt); err != nil {
		return err
	}
	_, err = s.waitPrompt(prompt)
	return err
}
