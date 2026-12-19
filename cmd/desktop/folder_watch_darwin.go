package main

/*
#cgo LDFLAGS: -framework CoreServices
#include <CoreServices/CoreServices.h>
#include <dispatch/dispatch.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <sys/mount.h>

typedef struct {
	FSEventStreamRef stream;
	dispatch_queue_t queue;
	atomic_bool dirty;
	atomic_bool historyDone;
} SizeWatch;

// HistoryDone is a sentinel. Any other event, even a dropped batch, invalidates the total.
static void sizeChanged(ConstFSEventStreamRef stream, void *ctx, size_t n,
                        void *paths, const FSEventStreamEventFlags flags[],
                        const FSEventStreamEventId ids[]) {
	SizeWatch *w = ctx;
	bool done = false;
	for (size_t i = 0; i < n; ++i) {
		if (flags[i] == kFSEventStreamEventFlagHistoryDone) done = true;
		else atomic_store(&w->dirty, true);
	}
	if (done) atomic_store(&w->historyDone, true);
}

static bool sizeHistoryDone(SizeWatch *w) { return atomic_load(&w->historyDone); }

static bool sizeVolume(dev_t dev, CFUUIDBytes *bytes) {
	CFUUIDRef uuid = FSEventsCopyUUIDForDevice(dev);
	if (!uuid) return false;
	*bytes = CFUUIDGetUUIDBytes(uuid);
	CFRelease(uuid);
	return true;
}

static SizeWatch *startSizeWatch(const char *path, uint64_t since) {
	struct statfs fs;
	if (statfs(path, &fs) != 0 || !(fs.f_flags & MNT_LOCAL)) return NULL;
	char *resolved = realpath(path, NULL);
	if (!resolved) return NULL;
	CFStringRef root = CFStringCreateWithFileSystemRepresentation(NULL, resolved);
	free(resolved);
	if (!root) return NULL;
	CFArrayRef paths = CFArrayCreate(NULL, (const void **)&root, 1, &kCFTypeArrayCallBacks);
	CFRelease(root);
	SizeWatch *w = calloc(1, sizeof(SizeWatch));
	if (!w) { CFRelease(paths); return NULL; }
	atomic_init(&w->dirty, false);
	atomic_init(&w->historyDone, false);
	FSEventStreamContext ctx = {0, w, NULL, NULL, NULL};
	w->stream = FSEventStreamCreate(NULL, sizeChanged, &ctx, paths,
		since ? since : kFSEventStreamEventIdSinceNow, 0.05,
		kFSEventStreamCreateFlagWatchRoot | kFSEventStreamCreateFlagFileEvents |
		kFSEventStreamCreateFlagNoDefer);
	CFRelease(paths);
	if (!w->stream) { free(w); return NULL; }
	w->queue = dispatch_queue_create("xfolder.size", DISPATCH_QUEUE_SERIAL);
	FSEventStreamSetDispatchQueue(w->stream, w->queue);
	if (FSEventStreamStart(w->stream)) return w;
	FSEventStreamInvalidate(w->stream);
	FSEventStreamRelease(w->stream);
	dispatch_release(w->queue);
	free(w);
	return NULL;
}

static bool sizeUnchanged(SizeWatch *w) {
	if (atomic_load(&w->dirty)) return false;
	FSEventStreamFlushSync(w->stream);
	return !atomic_load(&w->dirty);
}

static void stopSizeWatch(SizeWatch *w) {
	FSEventStreamStop(w->stream);
	FSEventStreamInvalidate(w->stream);
	FSEventStreamRelease(w->stream);
	// Dispose of the callback context after already enqueued callbacks.
	dispatch_queue_t queue = w->queue;
	dispatch_async_f(queue, w, free);
	dispatch_release(queue);
}
*/
import "C"

import (
	"encoding/hex"
	"os"
	"syscall"
	"time"
	"unsafe"
)

type macSizeWatch struct{ stream *C.SizeWatch }

func newSizeWatch(path string) sizeWatch {
	if w := openMacSizeWatch(path, 0); w != nil {
		return w
	}
	return nil
}

func openMacSizeWatch(path string, since uint64) *macSizeWatch {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	if s := C.startSizeWatch(p, C.uint64_t(since)); s != nil {
		return &macSizeWatch{s}
	}
	return nil
}

func (w macSizeWatch) observe(*os.File) bool { return true }
func (w macSizeWatch) unchanged() bool       { return bool(C.sizeUnchanged(w.stream)) }
func (w macSizeWatch) close()                { C.stopSizeWatch(w.stream) }

// Use a cursor from before enumeration, never the event ID at quit: a write
// during the scan or just before shutdown must be replayed on the next launch.
func sizeCheckpoint(info os.FileInfo) journalCheckpoint {
	stat := info.Sys().(*syscall.Stat_t)
	var uuid C.CFUUIDBytes
	if !C.sizeVolume(C.dev_t(stat.Dev), &uuid) {
		return journalCheckpoint{}
	}
	return journalCheckpoint{
		Volume: hex.EncodeToString(C.GoBytes(unsafe.Pointer(&uuid), 16)),
		File:   stat.Ino, Birth: stat.Birthtimespec.Nano(),
		Event: uint64(C.FSEventsGetCurrentEventId()),
	}
}

func resumeSizeWatch(path string, info os.FileInfo, saved journalCheckpoint, current func() error) sizeWatch {
	now := sizeCheckpoint(info)
	if saved.Event == 0 || saved.Event > now.Event || saved.Volume == "" ||
		now.Volume != saved.Volume || now.File != saved.File || now.Birth != saved.Birth {
		return nil
	}
	w := openMacSizeWatch(path, saved.Event)
	if w == nil {
		return nil
	}
	deadline := time.Now().Add(2 * time.Second)
	for !bool(C.sizeHistoryDone(w.stream)) {
		if current() != nil || time.Now().After(deadline) {
			w.close()
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return w
}
