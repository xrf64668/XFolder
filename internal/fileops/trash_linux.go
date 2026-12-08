package fileops

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const SystemTrashAvailable = true

func trashDirectory() (string, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return "", err
	}
	data, err := filepath.EvalSymlinks(data)
	return filepath.Join(data, "Trash"), err
}

func privateTrashFolder(path string) (fs.FileInfo, error) {
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, fmt.Errorf("unsafe system Trash directory: %s", path)
	}
	return info, nil
}

func trashInfoHeader(source string) string {
	path := (&url.URL{Path: source}).EscapedPath()
	return "[Trash Info]\nPath=" + path + "\nDeletionDate="
}

func mountID(path string) uint64 {
	var stat unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &stat); err == nil &&
		stat.Mask&unix.STATX_MNT_ID != 0 {
		return stat.Mnt_id
	}
	return 0
}

func volumeTrash(source string, id uint64) (string, string, error) {
	mounts, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return "", "", err
	}
	defer mounts.Close()
	match := strconv.FormatUint(id, 10)
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, "\\")
	scanner := bufio.NewScanner(mounts)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 6 || fields[0] != match {
			continue
		}
		top := unescape.Replace(fields[4])
		relative, err := filepath.Rel(top, source)
		if err != nil || relative == "." || !filepath.IsLocal(relative) {
			return "", "", errors.New("a mount point cannot be moved to system Trash")
		}
		uid := strconv.Itoa(os.Geteuid())
		first, _, _ := strings.Cut(relative, string(filepath.Separator))
		if first == ".Trash" || first == ".Trash-"+uid {
			return "", "", errors.New("the item is already in the system Trash")
		}
		shared := filepath.Join(top, ".Trash")
		if info, err := os.Lstat(shared); err == nil && info.IsDir() && info.Mode()&os.ModeSticky != 0 {
			private := filepath.Join(shared, uid)
			if _, err := privateTrashFolder(private); err == nil {
				return private, relative, nil
			}
		}
		return filepath.Join(top, ".Trash-"+uid), relative, nil
	}
	if err := scanner.Err(); err != nil {
		return "", "", err
	}
	return "", "", errors.New("could not locate system Trash for this mount; use the recovery area")
}

func moveToTrash(source string, expected fs.FileInfo) (string, error) {
	trash, err := trashDirectory()
	if err != nil {
		return "", err
	}
	if source == trash || strings.HasPrefix(source, trash+string(filepath.Separator)) {
		return "", errors.New("the item is already in the system Trash")
	}
	sourceMount := mountID(source)
	folderMount := mountID(filepath.Dir(trash))
	recordedPath := source
	if sourceMount != 0 && folderMount != 0 && sourceMount != folderMount {
		trash, recordedPath, err = volumeTrash(source, sourceMount)
		if err != nil {
			return "", err
		}
		if source == trash || strings.HasPrefix(source, trash+string(filepath.Separator)) {
			return "", errors.New("the item is already in the system Trash")
		}
	}
	if _, err := privateTrashFolder(trash); err != nil {
		return "", err
	}
	files, metadata := filepath.Join(trash, "files"), filepath.Join(trash, "info")
	folder, err := privateTrashFolder(files)
	if err != nil {
		return "", err
	}
	if _, err := privateTrashFolder(metadata); err != nil {
		return "", err
	}
	if folder.Sys().(*syscall.Stat_t).Dev != expected.Sys().(*syscall.Stat_t).Dev {
		return "", errors.New("the item is on another filesystem; use the recovery area")
	}
	if expected.IsDir() {
		if err := rejectDescendant(expected, files); err != nil {
			return "", err
		}
	}
	name := filepath.Base(source)
	for range 4 {
		destination := filepath.Join(files, name)
		record := filepath.Join(metadata, name+".trashinfo")
		err := writeTrashInfo(record, recordedPath)
		if err == nil {
			current, statErr := os.Lstat(source)
			if statErr != nil || !unchanged(expected, current) {
				return "", errors.Join(ErrSourceChanged, os.Remove(record))
			}
			err = renameExclusive(source, destination)
			if err == nil {
				return destination, nil
			}
			if cleanupErr := os.Remove(record); cleanupErr != nil {
				return "", errors.Join(err, cleanupErr)
			}
		}
		if !errors.Is(err, fs.ErrExist) && !errors.Is(err, syscall.ENAMETOOLONG) {
			return "", err
		}
		name = rand.Text()
	}
	return "", errors.New("could not reserve a name in the system Trash")
}

func writeTrashInfo(path, source string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(trashInfoHeader(source) + time.Now().Format("2006-01-02T15:04:05") + "\n")
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func removeTrashInfo(path, original string) error {
	files := filepath.Dir(path)
	trash := filepath.Dir(files)
	if filepath.Base(files) != "files" {
		return errors.New("the item was restored, but its Trash directory is unknown")
	}
	uid := strconv.Itoa(os.Geteuid())
	top := filepath.Dir(trash)
	var relativeTo string
	switch {
	case filepath.Base(trash) == "Trash":
	case filepath.Base(trash) == ".Trash-"+uid:
		relativeTo = top
	case filepath.Base(trash) == uid && filepath.Base(top) == ".Trash":
		relativeTo = filepath.Dir(top)
	default:
		return errors.New("the item was restored, but its Trash directory is unknown")
	}
	if relativeTo != "" {
		relative, err := filepath.Rel(relativeTo, original)
		if err != nil || !filepath.IsLocal(relative) {
			return errors.New("the item was restored, but its Trash path is outside the mount")
		}
		original = relative
	}
	record := filepath.Join(filepath.Dir(files), "info", filepath.Base(path)+".trashinfo")
	info, err := os.Lstat(record)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 32<<10 {
		return errors.New("the item was restored, but its Trash metadata changed")
	}
	data, err := os.ReadFile(record)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(string(data), trashInfoHeader(original)) {
		return errors.New("the item was restored, but its Trash metadata changed")
	}
	current, err := os.Lstat(record)
	if err != nil || !unchanged(info, current) {
		return errors.New("the item was restored, but its Trash metadata changed")
	}
	return os.Remove(record)
}
