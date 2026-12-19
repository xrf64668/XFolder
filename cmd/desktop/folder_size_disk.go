package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Each workspace has an independent, disposable cache. Files are read lazily,
// only for paths resolved from the current selection, never at startup.
type sizeStore string

const (
	maxSizeRecord = 32 << 20
	maxSizeStore  = 128 << 20
	maxSizeNodes  = 250000
)

type journalCheckpoint struct {
	Volume string
	File   uint64
	Birth  int64
	Event  uint64
}

type sizeRecord struct {
	Key       string
	Modified  int64
	Bytes     int64
	Journal   journalCheckpoint
	Nodes     []sizeNode `json:",omitempty"`
	nameBytes int
}

// Without a persistent change journal, keep relative names and metadata for
// direct validation. No file contents are opened and no symlinks are followed.
type sizeNode struct {
	Name     string
	Modified int64
	Size     int64 // -1 for a directory
	Changed  int64
}

func sizeRecordKey(path string) string {
	digest := sha256.Sum256([]byte(filepath.Clean(path)))
	return "v1-" + hex.EncodeToString(digest[:]) + ".size"
}

func (s sizeStore) begin(path string, info os.FileInfo) *sizeRecord {
	if s == "" {
		return nil
	}
	// Writing a cache inside the measured tree would invalidate its own total.
	if rel, err := filepath.Rel(path, string(s)); err == nil && filepath.IsLocal(rel) {
		return nil
	}
	r := &sizeRecord{Key: sizeRecordKey(path), Modified: info.ModTime().UnixNano(), Journal: sizeCheckpoint(info)}
	if runtime.GOOS == "darwin" && r.Journal.Event == 0 {
		return nil
	}
	return r
}

func (r *sizeRecord) add(name string, info os.FileInfo, dir *os.File) bool {
	r.nameBytes += len(name)
	if len(r.Nodes) >= maxSizeNodes || r.nameBytes > maxSizeRecord || !utf8.ValidString(name) {
		return false
	}
	node := sizeNode{Name: name, Modified: info.ModTime().UnixNano(), Size: info.Size()}
	if info.IsDir() {
		node.Size = -1
		var ok bool
		node.Changed, ok = sizeDirectoryChange(dir, info)
		if !ok {
			return false
		}
	}
	r.Nodes = append(r.Nodes, node)
	return true
}

func (r *sizeRecord) validate(path string, current func() error) sizeWatch {
	if len(r.Nodes) == 0 || len(r.Nodes) > maxSizeNodes || r.Nodes[0].Name != "." || r.Nodes[0].Size != -1 {
		return nil
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil
	}
	defer root.Close()
	w := newSizeWatch(path)
	if w == nil {
		return nil
	}
	for _, node := range r.Nodes {
		if current() != nil || !node.valid(root, w) {
			w.close()
			return nil
		}
	}
	return w
}

func (n sizeNode) valid(root *os.Root, w sizeWatch) bool {
	if !filepath.IsLocal(n.Name) {
		return false
	}
	info, err := root.Lstat(n.Name)
	if err != nil || info.ModTime().UnixNano() != n.Modified {
		return false
	}
	if n.Size != -1 {
		return info.Mode().IsRegular() && info.Size() == n.Size
	}
	if !info.IsDir() {
		return false
	}
	// Install the live watch before the final metadata check, so that
	// concurrent writes cannot fall between validation and monitoring.
	sub, err := root.OpenRoot(n.Name)
	if err != nil {
		return false
	}
	defer sub.Close()
	dir, err := sub.Open(".")
	if err != nil {
		return false
	}
	defer dir.Close()
	if !w.observe(dir) {
		return false
	}
	opened, err := dir.Stat()
	if err != nil || !os.SameFile(info, opened) || opened.ModTime().UnixNano() != n.Modified {
		return false
	}
	changed, ok := sizeDirectoryChange(dir, opened)
	return ok && n.Changed == changed
}

func (s sizeStore) restore(path string, info os.FileInfo, current func() error) *folderSizeCacheEntry {
	if s == "" {
		return nil
	}
	key := sizeRecordKey(path)
	file := filepath.Join(string(s), key)
	fi, err := os.Lstat(file)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxSizeRecord || fi.Size() <= sha256.Size {
		return nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSizeRecord+1))
	f.Close()
	if err != nil || int64(len(data)) != fi.Size() {
		return nil
	}
	body := data[sha256.Size:]
	sum := sha256.Sum256(body)
	var record sizeRecord
	if !bytes.Equal(sum[:], data[:sha256.Size]) || json.Unmarshal(body, &record) != nil ||
		record.Key != key || record.Modified != info.ModTime().UnixNano() || record.Bytes < 0 || current() != nil {
		return nil
	}
	var watch sizeWatch
	if record.Journal.Event != 0 {
		watch = resumeSizeWatch(path, info, record.Journal, current)
	} else {
		watch = record.validate(path, current)
	}
	if watch == nil {
		return nil
	}
	actual, err := os.Lstat(path)
	if err != nil || !sameFolderSizeSource(info, actual) || !watch.unchanged() || current() != nil {
		watch.close()
		return nil
	}
	now := time.Now()
	_ = os.Chtimes(file, now, now)
	return &folderSizeCacheEntry{info: info, watch: watch, folderSizeResult: folderSizeResult{Bytes: record.Bytes}}
}

// Keep cache I/O independent of the workspace state file and non-fatal. Atomic
// replacement lets different XFolder windows share results without torn reads.
func (s sizeStore) save(record *sizeRecord) {
	body, err := json.Marshal(record)
	if err != nil || len(body)+sha256.Size > maxSizeRecord {
		return
	}
	dir := string(s)
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return
	}
	tmp, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	sum := sha256.Sum256(body)
	_, err = tmp.Write(sum[:])
	if err == nil {
		_, err = tmp.Write(body)
	}
	if tmp.Close() != nil || err != nil || os.Rename(tmp.Name(), filepath.Join(dir, record.Key)) != nil {
		return
	}
	s.trim()
}

func (s sizeStore) trim() {
	files, err := os.ReadDir(string(s))
	if err != nil {
		return
	}
	var entries []os.FileInfo
	for _, f := range files {
		name := f.Name()
		if len(name) != len("v1-.size")+sha256.Size*2 || !strings.HasPrefix(name, "v1-") || !strings.HasSuffix(name, ".size") {
			continue
		}
		if _, err := hex.DecodeString(name[3 : len(name)-5]); err != nil {
			continue
		}
		if fi, err := f.Info(); err == nil && fi.Mode().IsRegular() {
			entries = append(entries, fi)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ModTime().After(entries[j].ModTime()) })
	var total int64
	for i, fi := range entries {
		total += fi.Size()
		if i >= folderSizeCacheLimit || total > maxSizeStore {
			_ = os.Remove(filepath.Join(string(s), fi.Name()))
		}
	}
}
