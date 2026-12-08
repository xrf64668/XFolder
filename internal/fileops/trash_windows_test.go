package fileops

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsRecycleCallbackRejectsPermanentDeletionAndChangedSource(t *testing.T) {
	sink := &recycleSink{}
	path := filepath.Join(t.TempDir(), "original.txt")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	item := &recycleItem{}
	state := &recycleState{source: path, expected: info, item: item}
	recycleProgress.Store(sink, state)
	defer recycleProgress.Delete(sink)
	if beforeRecycle(sink, 0, item) != shellAbort || state.err == nil {
		t.Fatal("a non-recycling delete was allowed")
	}
	state.err = nil
	if beforeRecycle(sink, transferRecyclePossible, item) != 0 {
		t.Fatalf("safe Shell callback was refused: %v", state.err)
	}
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if beforeRecycle(sink, transferRecyclePossible, item) != shellAbort || state.err != ErrSourceChanged {
		t.Fatal("a stale selection was allowed")
	}
	state.err = nil
	if afterRecycle(sink, 0, 0, 0, 0) != shellAbort || state.recycled {
		t.Fatal("completion without a Recycle Bin item was accepted")
	}
}
