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
} SizeWatch;

// Any event, including a dropped batch or a moved root, invalidates the total.
static void sizeChanged(ConstFSEventStreamRef stream, void *ctx, size_t n,
                        void *paths, const FSEventStreamEventFlags flags[],
                        const FSEventStreamEventId ids[]) {
	SizeWatch *w = ctx;
	atomic_store(&w->dirty, true);
}

static SizeWatch *startSizeWatch(const char *path) {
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
	FSEventStreamContext ctx = {0, w, NULL, NULL, NULL};
	w->stream = FSEventStreamCreate(NULL, sizeChanged, &ctx, paths,
		kFSEventStreamEventIdSinceNow, 0.05,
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
	"os"
	"unsafe"
)

type macSizeWatch struct{ stream *C.SizeWatch }

func newSizeWatch(path string) sizeWatch {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	if s := C.startSizeWatch(p); s != nil {
		return macSizeWatch{s}
	}
	return nil
}

func (w macSizeWatch) observe(*os.File) bool { return true }
func (w macSizeWatch) unchanged() bool       { return bool(C.sizeUnchanged(w.stream)) }
func (w macSizeWatch) close()                { C.stopSizeWatch(w.stream) }
