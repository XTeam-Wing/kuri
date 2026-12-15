//go:build darwin && cgo

package scan

/*
#include <sys/attr.h>
#include <sys/stat.h>
#include <sys/mount.h>
#include <sys/vnode.h>
#include <fcntl.h>
#include <unistd.h>

// Return a packed, fixed-width header followed by the UTF-8 filename.
// FSOPT_PACK_INVAL_ATTRS keeps the offsets stable; the returned bitmaps
// distinguish an unsupported attribute from a valid value of zero.
static int bulk(int fd, void *buf, size_t size, int extended) {
    struct attrlist al = {
        .bitmapcount = ATTR_BIT_MAP_COUNT,
        .commonattr = ATTR_CMN_RETURNED_ATTRS | ATTR_CMN_ERROR | ATTR_CMN_NAME |
            ATTR_CMN_DEVID | ATTR_CMN_OBJTYPE | ATTR_CMN_MODTIME |
            ATTR_CMN_FLAGS | ATTR_CMN_FILEID,
        .dirattr = ATTR_DIR_MOUNTSTATUS,
        .fileattr = ATTR_FILE_LINKCOUNT | ATTR_FILE_ALLOCSIZE,
        .forkattr = extended ? ATTR_CMNEXT_PRIVATESIZE : 0
    };
    return getattrlistbulk(fd, &al, buf, size, FSOPT_PACK_INVAL_ATTRS |
        (extended ? FSOPT_ATTR_CMN_EXTENDED : 0));
}

// This metadata call never opens a data fork, including on cloud placeholders.
static int private_size(const char *path, int64_t *result) {
    struct attrlist al = {
        .bitmapcount = ATTR_BIT_MAP_COUNT,
        .commonattr = ATTR_CMN_RETURNED_ATTRS,
        .forkattr = ATTR_CMNEXT_PRIVATESIZE
    };
    struct {
        uint32_t length;
        attribute_set_t attrs;
        off_t private_bytes;
    } value;
    if (getattrlist(path, &al, &value, sizeof(value),
        FSOPT_ATTR_CMN_EXTENDED | FSOPT_NOFOLLOW_ANY) ||
        !(value.attrs.forkattr & ATTR_CMNEXT_PRIVATESIZE))
        return -1;
    *result = value.private_bytes;
    return 0;
}
*/
import "C"

import (
	"encoding/binary"
	"strings"
	"syscall"
	"unsafe"
)

const (
	noFollow = C.O_NOFOLLOW_ANY
	dataLess = C.SF_DATALESS
	mntWait  = C.MNT_NOWAIT
	localFS  = C.MNT_LOCAL
)

func privateSize(path string) int64 {
	p, err := syscall.BytePtrFromString(path)
	var size C.int64_t
	if err != nil || C.private_size((*C.char)(unsafe.Pointer(p)), &size) < 0 {
		return -1
	}
	return int64(size)
}

func readBulk(fd int, b []byte, extended bool) (int, error) {
	var ext C.int
	if extended {
		ext = 1
	}
	n, err := C.bulk(C.int(fd), unsafe.Pointer(&b[0]), C.size_t(len(b)), ext)
	if n < 0 {
		return 0, err
	}
	return int(n), nil
}

// Only used for paths that are retained. Most entries are aggregated without
// ever allocating a Go string or constructing their full path.
func filename(b []byte) string {
	start := 28 + int(binary.LittleEndian.Uint32(b[28:]))
	end := start + int(binary.LittleEndian.Uint32(b[32:]))
	if end > len(b) || end <= start+1 || b[end-1] != 0 {
		return ""
	}
	return string(b[start : end-1])
}

// Darwin's attribute ABI aligns fields to 4 bytes. Header offsets are:
// length 0, returned attributes 4, error 24, name reference 28, device 36,
// vnode type 40, mtime 44, flags 60, inode 64. Starting at 72 only the
// attributes of the matching object kind are packed, then common extensions.
func (s *scanner) batch(a *aggregate, b []byte, n, levels int, dirs *[]Entry) error {
	const required = C.ATTR_CMN_NAME | C.ATTR_CMN_DEVID | C.ATTR_CMN_OBJTYPE |
		C.ATTR_CMN_MODTIME | C.ATTR_CMN_FLAGS | C.ATTR_CMN_FILEID
	const fileFields = C.ATTR_FILE_ALLOCSIZE | C.ATTR_FILE_LINKCOUNT
	u32, u64 := binary.LittleEndian.Uint32, binary.LittleEndian.Uint64
	for range n {
		if len(b) < 28 {
			return syscall.EIO
		}
		length := int(u32(b))
		if length < 28 || length > len(b) {
			return syscall.EIO
		}
		v := b[:length]
		b = b[length:]
		if u32(v[24:]) != 0 || u32(v[4:])&required != required || length < 72 {
			a.Errors++
			continue
		}
		if int32(u32(v[36:])) != s.dev || u32(v[60:])&(C.SF_DATALESS|C.SF_FIRMLINK) != 0 {
			continue
		}
		modified := int64(u64(v[44:]))
		switch u32(v[40:]) {
		case C.VDIR:
			if length < 76 || u32(v[12:])&C.ATTR_DIR_MOUNTSTATUS == 0 {
				a.Errors++
				continue
			}
			if u32(v[72:])&(C.DIR_MNTSTATUS_MNTPOINT|C.DIR_MNTSTATUS_TRIGGER) != 0 {
				continue
			}
			name := filename(v)
			if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
				a.Errors++
				continue
			}
			path := join(a.Path, name)
			if strings.EqualFold(name, "Kiri") && s.blocked(path) {
				continue
			}
			*dirs = append(*dirs, Entry{Path: path, Name: name, Dir: true, Modified: modified})
		case C.VREG:
			if length < 84 || u32(v[16:])&fileFields != fileFields {
				a.Errors++
				continue
			}
			size := int64(u64(v[76:]))
			private := int64(-1)
			if length >= 92 && u32(v[20:])&C.ATTR_CMNEXT_PRIVATESIZE != 0 {
				private = int64(u64(v[84:]))
			}
			file := leaf(size, private, modified, u32(v[72:]))
			a.addFile(file, u64(v[64:]), u32(v[72:]), private)
			if levels > 0 && a.candidate(size) {
				file.Name = filename(v)
				file.Path = join(a.Path, file.Name)
				a.keep(file)
			}
		}
	}
	return nil
}
