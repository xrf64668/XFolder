package fileops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCopyPreservesWindowsAlternateDataStream(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	file := filepath.Join(source, "report.txt")
	if err := os.WriteFile(file, []byte("report contents"), 0600); err != nil {
		t.Fatal(err)
	}
	base, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	var flags uint32
	err = windows.GetVolumeInformationByHandle(windows.Handle(base.Fd()), nil, 0, nil, nil, &flags, nil, 0)
	_ = base.Close()
	if err != nil {
		t.Fatal(err)
	}
	if flags&windows.FILE_NAMED_STREAMS == 0 {
		t.Skip("the test volume does not support Windows alternate data streams")
	}
	const name, value = ":Zone.Identifier", "[ZoneTransfer]\r\nZoneId=3\r\n"
	if err := os.WriteFile(file+name, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
	request := Request{Action: Copy, SourceDir: source, TargetDir: target, Name: filepath.Base(file)}
	result, err := Run(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if bytes, err := os.ReadFile(result.Destination + name); err != nil || string(bytes) != value {
		t.Fatalf("copied stream: %q, %v", bytes, err)
	}
	if _, err := Run(context.Background(), request); !errors.Is(err, os.ErrExist) {
		t.Fatalf("copy ignored the existing destination: %v", err)
	}
	if bytes, err := os.ReadFile(file + name); err != nil || string(bytes) != value {
		t.Fatalf("original stream after conflict: %q, %v", bytes, err)
	}
}

func TestCopyPreservesWindowsDiscretionaryACL(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	item := filepath.Join(source, "private.txt")
	if err := os.WriteFile(item, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	handle, err := os.Open(item)
	if err != nil {
		t.Fatal(err)
	}
	var flags uint32
	err = windows.GetVolumeInformationByHandle(windows.Handle(handle.Fd()), nil, 0, nil, nil, &flags, nil, 0)
	handle.Close()
	if err != nil {
		t.Fatal(err)
	}
	if flags&windows.FILE_PERSISTENT_ACLS == 0 {
		t.Skip("this filesystem has no persistent ACL")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	want, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := want.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(item, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|
		windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	want, err = windows.GetNamedSecurityInfo(item, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Run(context.Background(), Request{Action: Copy, SourceDir: source, TargetDir: target, Name: filepath.Base(item)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := windows.GetNamedSecurityInfo(result.Destination, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != want.String() {
		t.Fatalf("copied DACL = %s, want %s", got, want)
	}
}
