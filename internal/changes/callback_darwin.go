//go:build darwin && cgo

package changes

/*
#include <CoreServices/CoreServices.h>
#include <stdint.h>
*/
import "C"

import (
	"runtime/cgo"
	"unsafe"
)

const (
	dropped = C.kFSEventStreamEventFlagMustScanSubDirs | C.kFSEventStreamEventFlagUserDropped | C.kFSEventStreamEventFlagKernelDropped |
		C.kFSEventStreamEventFlagEventIdsWrapped | C.kFSEventStreamEventFlagMount | C.kFSEventStreamEventFlagUnmount
	directory   = C.kFSEventStreamEventFlagItemIsDir
	leaf        = C.kFSEventStreamEventFlagItemIsFile | C.kFSEventStreamEventFlagItemIsSymlink
	rootChanged = C.kFSEventStreamEventFlagRootChanged
)

//export kuriReceiveChanges
func kuriReceiveChanges(token C.uintptr_t, count C.size_t, paths **C.char, flags *C.uint32_t) {
	w := cgo.Handle(token).Value().(*Watch)
	w.mu.Lock()
	defer w.mu.Unlock()
	if count == 0 || paths == nil || flags == nil || count > 1<<20 {
		w.invalidate()
		return
	}
	names, events := unsafe.Slice(paths, int(count)), unsafe.Slice(flags, int(count))
	for i, f := range events {
		if !w.accept(uint32(f)) {
			continue
		}
		if names[i] == nil {
			w.invalidate()
			continue
		}
		w.add(C.GoString(names[i]), f&directory != 0)
	}
}

func (w *Watch) accept(f uint32) bool {
	if f&rootChanged != 0 {
		w.broken = true
		w.invalidate()
	}
	if w.full || w.broken {
		return false
	}
	if f&dropped != 0 || f&(directory|leaf) == 0 {
		w.invalidate()
		return false
	}
	return true
}
