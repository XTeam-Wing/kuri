// Package desktop hosts Kuri's local interface in a native macOS window.
package desktop

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>

void kuriRun(const char *url);
char *kuriReveal(const char *path);
char *kuriTrash(const char *path, char **destination);
*/
import "C"

import (
	"errors"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"
	"unsafe"
)

// Run must be called from the locked process main thread. It returns on quit.
func Run(start string) {
	u, err := url.Parse(start)
	if err != nil || u.Scheme != "http" || u.User != nil ||
		(u.Hostname() != "localhost" && !net.ParseIP(u.Hostname()).IsLoopback()) {
		panic("栗子仅支持本机 HTTP 服务")
	}
	raw := C.CString(start)
	defer C.free(unsafe.Pointer(raw))
	C.kuriRun(raw)
}

// Pass only absolute, unambiguous names across the C string boundary.
func nativePath(path string) (*C.char, error) {
	if !filepath.IsAbs(path) || path == "/" || filepath.Clean(path) != path ||
		strings.IndexByte(path, 0) >= 0 || !utf8.ValidString(path) {
		return nil, errors.New("需要有效的本机绝对路径")
	}
	return C.CString(path), nil
}

func nativeError(message *C.char) error {
	if message == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(message))
	return errors.New(C.GoString(message))
}

// Reveal asks Finder to select an existing file or directory.
func Reveal(path string) error {
	raw, err := nativePath(path)
	if err != nil {
		return err
	}
	defer C.free(unsafe.Pointer(raw))
	return nativeError(C.kuriReveal(raw))
}

// Trash returns the actual URL path chosen by Finder, including collision suffixes.
// The caller is responsible for checking the item against the approved selection.
func Trash(path string) (string, error) {
	raw, err := nativePath(path)
	if err != nil {
		return "", err
	}
	defer C.free(unsafe.Pointer(raw))
	var moved *C.char
	if err := nativeError(C.kuriTrash(raw, &moved)); err != nil {
		return "", err
	}
	defer C.free(unsafe.Pointer(moved))
	return C.GoString(moved), nil
}
