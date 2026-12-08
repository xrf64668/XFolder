package main

import (
	"errors"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	credentialGeneric       = 1
	credentialPersistLocal  = 2
	archiveCredentialPrefix = archivePasswordService + "/"
)

// Layout of CREDENTIALW in wincred.h.
type archiveCredential struct {
	flags       uint32
	kind        uint32
	target      *uint16
	comment     *uint16
	lastWritten windows.Filetime
	size        uint32
	blob        *byte
	persist     uint32
	attributes  uint32
	values      unsafe.Pointer
	alias       *uint16
	user        *uint16
}

var (
	archiveWinCred       = windows.NewLazySystemDLL("advapi32.dll")
	archiveCredEnumerate = archiveWinCred.NewProc("CredEnumerateW")
	archiveCredRead      = archiveWinCred.NewProc("CredReadW")
	archiveCredWrite     = archiveWinCred.NewProc("CredWriteW")
	archiveCredDelete    = archiveWinCred.NewProc("CredDeleteW")
	archiveCredFree      = archiveWinCred.NewProc("CredFree")
)

func archivePasswordNames(bool) ([]string, bool, error) {
	filter := windows.StringToUTF16Ptr(archiveCredentialPrefix + "*")
	var count uint32
	var entries **archiveCredential
	ok, _, err := archiveCredEnumerate.Call(uintptr(unsafe.Pointer(filter)), 0, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&entries)))
	if ok == 0 {
		if errors.Is(err, windows.ERROR_NOT_FOUND) {
			return nil, false, nil
		}
		return nil, false, archiveCredentialError(err)
	}
	defer archiveCredFree.Call(uintptr(unsafe.Pointer(entries)))
	names := make([]string, 0, count)
	for _, entry := range unsafe.Slice(entries, int(count)) {
		if entry.kind != credentialGeneric {
			continue
		}
		if name, matched := strings.CutPrefix(windows.UTF16PtrToString(entry.target), archiveCredentialPrefix); matched {
			if normalized, err := normalizeArchivePasswordName(name); err == nil && normalized == name {
				names = append(names, name)
			}
		}
	}
	return names, false, nil
}

func readCredential(service, name string) (string, error) {
	target := windows.StringToUTF16Ptr(service + "/" + name)
	var entry *archiveCredential
	ok, _, err := archiveCredRead.Call(uintptr(unsafe.Pointer(target)), credentialGeneric, 0, uintptr(unsafe.Pointer(&entry)))
	if ok == 0 {
		return "", archiveCredentialError(err)
	}
	defer archiveCredFree.Call(uintptr(unsafe.Pointer(entry)))
	if entry.blob == nil || entry.size == 0 || entry.size > 1024 {
		return "", errors.New("the saved archive password is invalid")
	}
	password := unsafe.Slice(entry.blob, int(entry.size))
	defer clear(password)
	return string(password), nil
}

func addCredential(service, name, password string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	mutex, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(`Global\XFolder.ArchivePasswords.`+user.User.Sid.String()))
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	defer windows.CloseHandle(mutex)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	status, err := windows.WaitForSingleObject(mutex, 5000)
	if err != nil {
		return err
	}
	if status != windows.WAIT_OBJECT_0 && status != windows.WAIT_ABANDONED {
		return errors.New("another archive password update is running")
	}
	defer windows.ReleaseMutex(mutex)

	target := windows.StringToUTF16Ptr(service + "/" + name)
	var entry *archiveCredential
	ok, _, lookupErr := archiveCredRead.Call(uintptr(unsafe.Pointer(target)), credentialGeneric, 0, uintptr(unsafe.Pointer(&entry)))
	if ok != 0 {
		archiveCredFree.Call(uintptr(unsafe.Pointer(entry)))
		return errArchivePasswordExists
	}
	if !errors.Is(lookupErr, windows.ERROR_NOT_FOUND) {
		return archiveCredentialError(lookupErr)
	}
	secret := []byte(password)
	defer clear(secret)
	credential := archiveCredential{kind: credentialGeneric, target: target, size: uint32(len(secret)), blob: &secret[0], persist: credentialPersistLocal}
	ok, _, err = archiveCredWrite.Call(uintptr(unsafe.Pointer(&credential)), 0)
	if ok == 0 {
		return archiveCredentialError(err)
	}
	return nil
}

func deleteCredential(service, name string) error {
	target := windows.StringToUTF16Ptr(service + "/" + name)
	ok, _, err := archiveCredDelete.Call(uintptr(unsafe.Pointer(target)), credentialGeneric, 0)
	if ok == 0 {
		return archiveCredentialError(err)
	}
	return nil
}

func archiveCredentialError(err error) error {
	switch {
	case errors.Is(err, windows.ERROR_NOT_FOUND):
		return errArchivePasswordMissing
	case errors.Is(err, windows.ERROR_NO_SUCH_LOGON_SESSION), errors.Is(err, windows.ERROR_NOT_SUPPORTED):
		return errArchivePasswordStoreUnavailable
	default:
		return err
	}
}
