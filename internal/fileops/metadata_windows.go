package fileops

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

type namedDataStream struct {
	name string
	size int64
}

var reopenMetadataFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReOpenFile")

func copyAccessControl(source *os.File, name string) error {
	target, err := os.Open(name)
	if err != nil {
		return err
	}
	defer target.Close()
	sourceHandle, targetHandle := windows.Handle(source.Fd()), windows.Handle(target.Fd())
	for _, handle := range []windows.Handle{sourceHandle, targetHandle} {
		var flags uint32
		if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &flags, nil, 0); err == nil && flags&windows.FILE_PERSISTENT_ACLS == 0 {
			return nil
		}
	}
	descriptor, err := windows.GetSecurityInfo(sourceHandle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read Windows access control: %w", err)
	}
	acl, _, err := descriptor.DACL()
	if err != nil || acl == nil {
		// Keep the target's default ACL when the source grants unrestricted access.
		if err == nil || errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
			return nil
		}
		return fmt.Errorf("read Windows discretionary ACL: %w", err)
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	const flags = windows.FILE_FLAG_OPEN_REPARSE_POINT | windows.FILE_FLAG_BACKUP_SEMANTICS
	// SetSecurityInfo reads the target DACL while applying its protection flags.
	raw, _, callErr := reopenMetadataFile.Call(uintptr(targetHandle), windows.READ_CONTROL|windows.WRITE_DAC, share, flags)
	writable := windows.Handle(raw)
	if writable == windows.InvalidHandle {
		return fmt.Errorf("open Windows access control for writing: %w", callErr)
	}
	defer windows.CloseHandle(writable)
	// Snapshot the effective ACL so the staging directory cannot add inheritable permissions.
	err = windows.SetSecurityInfo(writable, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	runtime.KeepAlive(descriptor)
	if err != nil {
		return fmt.Errorf("preserve Windows access control: %w", err)
	}
	return nil
}

func copyExtendedMetadata(ctx context.Context, source, destination *os.File) error {
	sourceHandle, destinationHandle := windows.Handle(source.Fd()), windows.Handle(destination.Fd())
	streams, err := namedStreams(sourceHandle)
	if err != nil {
		return fmt.Errorf("read Windows data streams: %w", err)
	}
	for _, stream := range streams {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := copyNamedStream(ctx, sourceHandle, destinationHandle, stream); err != nil {
			return fmt.Errorf("copy Windows data stream %s: %w", stream.name, err)
		}
	}
	return nil
}

func namedStreams(handle windows.Handle) ([]namedDataStream, error) {
	var flags uint32
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &flags, nil, 0); err == nil && flags&windows.FILE_NAMED_STREAMS == 0 {
		return nil, nil
	}
	for size := uint32(4096); size <= 4<<20; size *= 2 {
		data := make([]byte, size)
		err := windows.GetFileInformationByHandleEx(handle, windows.FileStreamInfo, &data[0], size)
		switch {
		case err == nil:
			return parseNamedStreams(data)
		case errors.Is(err, windows.ERROR_HANDLE_EOF), errors.Is(err, windows.ERROR_INVALID_FUNCTION), errors.Is(err, windows.ERROR_NOT_SUPPORTED):
			return nil, nil
		case errors.Is(err, windows.ERROR_MORE_DATA), errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER), errors.Is(err, windows.ERROR_BAD_LENGTH):
			continue
		default:
			return nil, err
		}
	}
	return nil, errors.New("too many Windows data streams")
}

func parseNamedStreams(data []byte) ([]namedDataStream, error) {
	const header = 24
	var streams []namedDataStream
	for {
		if len(data) < header {
			return nil, errors.New("truncated Windows data stream information")
		}
		next := int(binary.LittleEndian.Uint32(data[:4]))
		length := int(binary.LittleEndian.Uint32(data[4:8]))
		size := int64(binary.LittleEndian.Uint64(data[8:16]))
		if length <= 0 || length%2 != 0 || length > len(data)-header || size < 0 {
			return nil, errors.New("invalid Windows data stream information")
		}
		units := make([]uint16, length/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(data[header+2*i:])
		}
		name := string(utf16.Decode(units))
		inner, hasPrefix := strings.CutPrefix(name, ":")
		inner, hasSuffix := strings.CutSuffix(inner, ":$DATA")
		if !hasPrefix || !hasSuffix || strings.ContainsAny(inner, ":/\\\x00") {
			return nil, errors.New("invalid Windows data stream name")
		}
		if inner != "" {
			streams = append(streams, namedDataStream{name, size})
		}
		if next == 0 {
			return streams, nil
		}
		if next < header+length || next%8 != 0 || next > len(data) {
			return nil, errors.New("invalid Windows data stream offset")
		}
		data = data[next:]
	}
}

func copyNamedStream(ctx context.Context, source, destination windows.Handle, stream namedDataStream) (result error) {
	input, err := openNamedStream(source, stream.name, windows.GENERIC_READ, windows.OPEN_EXISTING)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := openNamedStream(destination, stream.name, windows.GENERIC_WRITE, windows.CREATE_NEW)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, output.Close()) }()
	size, err := io.Copy(output, cancellableReader{ctx: ctx, input: input})
	if err != nil {
		return err
	}
	if size != stream.size {
		return ErrSourceChanged
	}
	return output.Sync()
}

func openNamedStream(file windows.Handle, name string, access, disposition uint32) (*os.File, error) {
	const fileNameOpened = 8
	buffer := make([]uint16, 512)
	length, err := windows.GetFinalPathNameByHandle(file, &buffer[0], uint32(len(buffer)), fileNameOpened)
	if err != nil {
		return nil, err
	}
	if length >= uint32(len(buffer)) {
		buffer = make([]uint16, length+1)
		length, err = windows.GetFinalPathNameByHandle(file, &buffer[0], uint32(len(buffer)), fileNameOpened)
		if err != nil {
			return nil, err
		}
	}
	if length == 0 || length >= uint32(len(buffer)) {
		return nil, ErrSourceChanged
	}
	path := windows.UTF16ToString(buffer[:length]) + name
	encoded, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	const flags = windows.FILE_FLAG_OPEN_REPARSE_POINT | windows.FILE_FLAG_BACKUP_SEMANTICS
	handle, err := windows.CreateFile(encoded, access, share, nil, disposition, flags, 0)
	if err != nil {
		return nil, err
	}
	var base, attached windows.ByHandleFileInformation
	if err := errors.Join(windows.GetFileInformationByHandle(file, &base), windows.GetFileInformationByHandle(handle, &attached)); err != nil {
		windows.CloseHandle(handle)
		return nil, err
	}
	if base.FileIndexHigh == 0 && base.FileIndexLow == 0 || base.VolumeSerialNumber != attached.VolumeSerialNumber ||
		base.FileIndexHigh != attached.FileIndexHigh || base.FileIndexLow != attached.FileIndexLow {
		windows.CloseHandle(handle)
		return nil, ErrSourceChanged
	}
	return os.NewFile(uintptr(handle), path), nil
}
