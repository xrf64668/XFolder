package main

// #cgo LDFLAGS: -framework Security
// #include <Security/Security.h>
// #include <stdlib.h>
// OSStatus xfolderArchivePasswordNames(void **data, int *length);
// OSStatus xfolderArchivePasswordRead(const char *service, const char *name, void **data, int *length);
// OSStatus xfolderArchivePasswordAdd(const char *service, const char *name, const char *password);
// OSStatus xfolderArchivePasswordDelete(const char *service, const char *name);
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"unsafe"
)

func archivePasswordNames(bool) ([]string, bool, error) {
	var data unsafe.Pointer
	var length C.int
	status := C.xfolderArchivePasswordNames(&data, &length)
	if status == C.errSecItemNotFound {
		return []string{}, false, nil
	}
	if status != C.errSecSuccess {
		return nil, false, archiveKeychainError(status)
	}
	defer C.free(data)
	var names []string
	if err := json.Unmarshal(C.GoBytes(data, length), &names); err != nil {
		return nil, false, err
	}
	return names, false, nil
}

func readCredential(service, name string) (string, error) {
	scope := C.CString(service)
	defer C.free(unsafe.Pointer(scope))
	account := C.CString(name)
	defer C.free(unsafe.Pointer(account))
	var data unsafe.Pointer
	var length C.int
	if status := C.xfolderArchivePasswordRead(scope, account, &data, &length); status != C.errSecSuccess {
		return "", archiveKeychainError(status)
	}
	defer C.free(data)
	return C.GoStringN((*C.char)(data), length), nil
}

func addCredential(service, name, password string) error {
	scope := C.CString(service)
	defer C.free(unsafe.Pointer(scope))
	account, secret := C.CString(name), C.CString(password)
	defer C.free(unsafe.Pointer(account))
	defer C.free(unsafe.Pointer(secret))
	return archiveKeychainError(C.xfolderArchivePasswordAdd(scope, account, secret))
}

func deleteCredential(service, name string) error {
	scope := C.CString(service)
	defer C.free(unsafe.Pointer(scope))
	account := C.CString(name)
	defer C.free(unsafe.Pointer(account))
	return archiveKeychainError(C.xfolderArchivePasswordDelete(scope, account))
}

func archiveKeychainError(status C.OSStatus) error {
	switch status {
	case C.errSecSuccess:
		return nil
	case C.errSecItemNotFound:
		return errArchivePasswordMissing
	case C.errSecDuplicateItem:
		return errArchivePasswordExists
	case C.errSecAuthFailed, C.errSecInteractionNotAllowed, C.errSecUserCanceled:
		return errors.New("Keychain access was denied or cancelled")
	default:
		return fmt.Errorf("Keychain could not complete the archive password operation (%d)", int32(status))
	}
}
