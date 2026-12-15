//go:build darwin && cgo

package changes

/*
#cgo LDFLAGS: -framework CoreServices -framework CoreFoundation
#include <CoreServices/CoreServices.h>
#include <dispatch/dispatch.h>
#include <stdint.h>
#include <stdlib.h>

extern void kuriReceiveChanges(uintptr_t token, size_t count, char **paths, uint32_t *flags);

typedef struct {
    FSEventStreamRef stream;
    dispatch_queue_t queue;
} KuriEvents;

static void receive(ConstFSEventStreamRef stream, void *context, size_t count,
                    void *paths, const FSEventStreamEventFlags *flags, const FSEventStreamEventId *ids) {
    kuriReceiveChanges((uintptr_t)context, count, (char **)paths, (uint32_t *)flags);
}

static void drain(void *context) {}

static void flushEvents(KuriEvents *s) {
    FSEventStreamFlushSync(s->stream);
    dispatch_sync_f(s->queue, NULL, drain);
}

static void disposeEvents(KuriEvents *s) {
    FSEventStreamInvalidate(s->stream);
    dispatch_sync_f(s->queue, NULL, drain);
    FSEventStreamRelease(s->stream);
    dispatch_release(s->queue);
    free(s);
}

static KuriEvents *startEvents(const char *root, uintptr_t token) {
    CFStringRef dir = CFStringCreateWithFileSystemRepresentation(NULL, root);
    if (!dir) return NULL;
    CFArrayRef dirs = CFArrayCreate(NULL, (const void **)&dir, 1, &kCFTypeArrayCallBacks);
    CFRelease(dir);
    if (!dirs) return NULL;
    KuriEvents *s = calloc(1, sizeof(KuriEvents));
    if (!s) { CFRelease(dirs); return NULL; }
    s->queue = dispatch_queue_create("local.kuri.changes", DISPATCH_QUEUE_SERIAL);
    if (!s->queue) { CFRelease(dirs); free(s); return NULL; }
    FSEventStreamContext info = {0, (void *)token, NULL, NULL, NULL};
    s->stream = FSEventStreamCreate(NULL, receive, &info, dirs, kFSEventStreamEventIdSinceNow,
        0.025, kFSEventStreamCreateFlagFileEvents | kFSEventStreamCreateFlagWatchRoot |
        kFSEventStreamCreateFlagNoDefer);
    CFRelease(dirs);
    if (!s->stream) { dispatch_release(s->queue); free(s); return NULL; }
    FSEventStreamSetDispatchQueue(s->stream, s->queue);
    if (!FSEventStreamStart(s->stream)) { disposeEvents(s); return NULL; }
    return s;
}
*/
import "C"

import (
	"runtime/cgo"
	"time"
	"unsafe"
)

type source struct {
	ptr    *C.KuriEvents
	handle cgo.Handle
}

func start(w *Watch) stream {
	dir := C.CString(w.root)
	defer C.free(unsafe.Pointer(dir))
	handle := cgo.NewHandle(w)
	ptr := C.startEvents(dir, C.uintptr_t(handle))
	if ptr == nil {
		handle.Delete()
		return nil
	}
	return &source{ptr, handle}
}

func (s *source) flush() {
	// FlushSync drains the daemon and dispatch queue, but a just-completed
	// filesystem write can still be in transit from the kernel to fseventsd.
	// Allow two observed delivery intervals at the batch boundary. A later
	// callback remains queued for the next scan; this is never a safety gate.
	C.flushEvents(s.ptr)
	time.Sleep(50 * time.Millisecond)
	C.flushEvents(s.ptr)
}

func (s *source) stop() {
	C.FSEventStreamStop(s.ptr.stream)
	C.disposeEvents(s.ptr)
	s.handle.Delete()
}
