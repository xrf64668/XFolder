package fileops

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const SystemTrashAvailable = true

const (
	shellAbort              = 0x80004004
	shellNoInterface        = 0x80004002
	transferRecyclePossible = 0x0080
	shellSilent             = 0x00000004
	shellNoErrorUI          = 0x00000400
	shellWarnOnPermanent    = 0x00004000
	shellNoConnectedItems   = 0x00002000
	shellEarlyFailure       = 0x00100000
	shellRecycleOnDelete    = 0x00080000
	shellAddUndoRecord      = 0x20000000
	driveFixed              = 3
)

var (
	recycleOLE          = windows.NewLazySystemDLL("ole32.dll")
	recycleShell        = windows.NewLazySystemDLL("shell32.dll")
	recycleInitialize   = recycleOLE.NewProc("CoInitializeEx")
	recycleUninitialize = recycleOLE.NewProc("CoUninitialize")
	recycleCreate       = recycleOLE.NewProc("CoCreateInstance")
	recycleShellItem    = recycleShell.NewProc("SHCreateItemFromParsingName")

	fileOperationClass = windows.GUID{Data1: 0x3ad05575, Data2: 0x8857, Data3: 0x4850, Data4: [8]byte{0x92, 0x77, 0x11, 0xb8, 0x5b, 0xdb, 0x8e, 0x09}}
	fileOperationIID   = windows.GUID{Data1: 0x947aab5f, Data2: 0x0a5c, Data3: 0x4c13, Data4: [8]byte{0xb4, 0xd6, 0x4b, 0xf7, 0x83, 0x6f, 0xc9, 0xf8}}
	shellItemIID       = windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
	recycleProgressIID = windows.GUID{Data1: 0x04b0f1a7, Data2: 0x9490, Data3: 0x44bc, Data4: [8]byte{0x96, 0xe1, 0x42, 0x9a, 0x31, 0x26, 0xa5, 0xe2}}
	unknownIID         = windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	recycleProgress    sync.Map
)

type recycleOperation struct {
	vtable *struct {
		queryInterface, addRef, release, advise, unadvise   uintptr
		flags, progressMessage, progressDialog, properties  uintptr
		owner, apply, applyAll, rename, renameAll, move     uintptr
		moveAll, copyItem, copyItems, deleteItem, deleteAll uintptr
		newItem, perform, aborted                           uintptr
	}
}

type recycleItem struct{ vtable *[8]uintptr }

type recycleSink struct {
	vtable *[19]uintptr
	refs   atomic.Uint32
}

type recycleState struct {
	source   string
	expected fs.FileInfo
	item     *recycleItem
	mu       sync.Mutex
	recycled bool
	err      error
}

func shellResult(operation string, code uintptr) error {
	if int32(code) < 0 {
		return fmt.Errorf("%s: HRESULT 0x%08x", operation, uint32(code))
	}
	return nil
}

func setupRecycleCallbacks() [19]uintptr {
	ok1 := windows.NewCallback(func(uintptr) uintptr { return 0 })
	ok2 := windows.NewCallback(func(uintptr, uintptr) uintptr { return 0 })
	ok3 := windows.NewCallback(func(uintptr, uintptr, uintptr) uintptr { return 0 })
	ok4 := windows.NewCallback(func(uintptr, uintptr, uintptr, uintptr) uintptr { return 0 })
	ok5 := windows.NewCallback(func(uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 })
	ok6 := windows.NewCallback(func(uintptr, uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 })
	ok7 := windows.NewCallback(func(uintptr, uintptr, uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 })
	ok8 := windows.NewCallback(func(uintptr, uintptr, uintptr, uintptr, uintptr, uintptr, uintptr, uintptr) uintptr { return 0 })
	return [19]uintptr{
		windows.NewCallback(func(sink *recycleSink, iid *windows.GUID, out **recycleSink) uintptr {
			if *iid != unknownIID && *iid != recycleProgressIID {
				*out = nil
				return shellNoInterface
			}
			sink.refs.Add(1)
			*out = sink
			return 0
		}),
		windows.NewCallback(func(sink *recycleSink) uintptr { return uintptr(sink.refs.Add(1)) }),
		windows.NewCallback(func(sink *recycleSink) uintptr { return uintptr(sink.refs.Add(^uint32(0))) }),
		ok1, ok2, ok4, ok6, ok5, ok7, ok5, ok7,
		windows.NewCallback(beforeRecycle),
		windows.NewCallback(afterRecycle),
		ok4, ok8, ok3, ok1, ok1, ok1,
	}
}

var recycleCallbacks = sync.OnceValue(setupRecycleCallbacks)

func beforeRecycle(sink *recycleSink, flags uintptr, item *recycleItem) uintptr {
	value, ok := recycleProgress.Load(sink)
	if !ok {
		return shellAbort
	}
	state := value.(*recycleState)
	state.mu.Lock()
	defer state.mu.Unlock()
	if flags&transferRecyclePossible == 0 {
		state.err = errors.New("Windows cannot recycle this item; use the recovery area")
		return shellAbort
	}
	if item == nil || state.item == nil {
		state.err = ErrSourceChanged
		return shellAbort
	}
	if item != state.item {
		const canonical = 0x10000000
		var order int32
		code, _, _ := syscall.SyscallN(item.vtable[7], uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(state.item)),
			canonical, uintptr(unsafe.Pointer(&order)))
		if int32(code) < 0 || order != 0 {
			state.err = ErrSourceChanged
			return shellAbort
		}
	}
	current, err := os.Lstat(state.source)
	if err != nil || !unchanged(state.expected, current) {
		state.err = ErrSourceChanged
		return shellAbort
	}
	return 0
}

func afterRecycle(sink *recycleSink, _, _ uintptr, result uintptr, recycledItem uintptr) uintptr {
	value, ok := recycleProgress.Load(sink)
	if !ok {
		return shellAbort
	}
	state := value.(*recycleState)
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.err != nil {
		return shellAbort
	}
	if err := shellResult("move to Recycle Bin", result); err != nil {
		state.err = err
		return shellAbort
	}
	if recycledItem == 0 {
		state.err = errors.New("Windows did not confirm that the item entered the Recycle Bin")
		return shellAbort
	}
	state.recycled = true
	return 0
}

func recycleSourcePath(path string) (*uint16, error) {
	volume := filepath.VolumeName(path)
	if !filepath.IsAbs(path) || len(volume) != 2 || volume[1] != ':' || path == volume+`\` {
		return nil, errors.New("the Recycle Bin requires an item on a local fixed drive; use the recovery area")
	}
	first, _, _ := strings.Cut(path[len(volume)+1:], `\`)
	if strings.EqualFold(first, "$Recycle.Bin") || strings.EqualFold(first, "RECYCLER") || strings.EqualFold(first, "RECYCLED") {
		return nil, errors.New("the item is already in the Recycle Bin")
	}
	root, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil {
		return nil, err
	}
	if windows.GetDriveType(root) != driveFixed {
		return nil, errors.New("the Recycle Bin requires an item on a local fixed drive; use the recovery area")
	}
	source, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	attributes, err := windows.GetFileAttributes(source)
	if err != nil {
		return nil, err
	}
	if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, errors.New("use the recovery area for links and other redirected items")
	}
	return source, nil
}

func moveToTrash(source string, expected fs.FileInfo) (string, error) {
	name, err := recycleSourcePath(source)
	if err != nil {
		return "", err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const apartmentThreaded = 2
	code, _, _ := recycleInitialize.Call(0, apartmentThreaded)
	if err := shellResult("initialize Windows Shell apartment", code); err != nil {
		return "", err
	}
	defer recycleUninitialize.Call()

	table := recycleCallbacks()
	sink := &recycleSink{vtable: &table}
	sink.refs.Store(1)
	state := &recycleState{source: source, expected: expected}
	var pin runtime.Pinner
	pin.Pin(sink)
	pin.Pin(&table)
	defer pin.Unpin()
	recycleProgress.Store(sink, state)
	defer recycleProgress.Delete(sink)

	var operation *recycleOperation
	const inProcessServer = 1
	code, _, _ = recycleCreate.Call(uintptr(unsafe.Pointer(&fileOperationClass)), 0, inProcessServer,
		uintptr(unsafe.Pointer(&fileOperationIID)), uintptr(unsafe.Pointer(&operation)))
	if err := shellResult("open Windows file operations", code); err != nil {
		return "", err
	}
	defer syscall.SyscallN(operation.vtable.release, uintptr(unsafe.Pointer(operation)))

	var item *recycleItem
	code, _, _ = recycleShellItem.Call(uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&shellItemIID)), uintptr(unsafe.Pointer(&item)))
	if err := shellResult("locate Windows Shell item", code); err != nil {
		return "", err
	}
	defer syscall.SyscallN(item.vtable[2], uintptr(unsafe.Pointer(item)))
	state.item = item

	address := uintptr(unsafe.Pointer(operation))
	flags := uintptr(shellSilent | shellNoErrorUI | shellWarnOnPermanent | shellNoConnectedItems | shellEarlyFailure | shellRecycleOnDelete | shellAddUndoRecord)
	code, _, _ = syscall.SyscallN(operation.vtable.flags, address, flags)
	if err := shellResult("request Recycle Bin operation", code); err != nil {
		return "", err
	}
	code, _, _ = syscall.SyscallN(operation.vtable.deleteItem, address, uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(sink)))
	if err := shellResult("queue Recycle Bin operation", code); err != nil {
		return "", err
	}
	code, _, _ = syscall.SyscallN(operation.vtable.perform, address)
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.err != nil {
		return "", state.err
	}
	if state.recycled {
		// Explorer owns the recycled Shell item and its native restore record.
		return "", nil
	}
	if err := shellResult("move to Recycle Bin", code); err != nil {
		return "", err
	}
	return "", errors.New("the Windows Recycle Bin operation did not complete")
}

func removeTrashInfo(_, _ string) error { return nil }
