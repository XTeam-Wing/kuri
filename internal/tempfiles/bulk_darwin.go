package tempfiles

/*
#include <sys/attr.h>
#include <sys/mount.h>
#include <sys/stat.h>
#include <sys/vnode.h>
#include <fcntl.h>
#include <unistd.h>

static int read_temp_dir(int fd, void *buf, size_t size) {
    struct attrlist attrs = {
        .bitmapcount = ATTR_BIT_MAP_COUNT,
        .commonattr = ATTR_CMN_RETURNED_ATTRS | ATTR_CMN_ERROR | ATTR_CMN_NAME |
            ATTR_CMN_DEVID | ATTR_CMN_OBJTYPE | ATTR_CMN_MODTIME | ATTR_CMN_CHGTIME |
            ATTR_CMN_OWNERID | ATTR_CMN_ACCESSMASK | ATTR_CMN_FLAGS |
            ATTR_CMN_USERACCESS | ATTR_CMN_FILEID,
        .dirattr = ATTR_DIR_MOUNTSTATUS,
        .fileattr = ATTR_FILE_LINKCOUNT | ATTR_FILE_TOTALSIZE | ATTR_FILE_ALLOCSIZE,
        .forkattr = ATTR_CMNEXT_PRIVATESIZE
    };
    return getattrlistbulk(fd, &attrs, buf, size, FSOPT_PACK_INVAL_ATTRS | FSOPT_ATTR_CMN_EXTENDED);
}

static int current_entry(int fd, const char *name, struct stat *st, int64_t *private_bytes) {
    if (fstatat(fd, name, st, AT_SYMLINK_NOFOLLOW) != 0)
        return -1;
    *private_bytes = -1;
    if (!S_ISREG(st->st_mode) || (st->st_flags & SF_DATALESS))
        return 0;
    struct attrlist attrs = {
        .bitmapcount = ATTR_BIT_MAP_COUNT,
        .commonattr = ATTR_CMN_RETURNED_ATTRS,
        .forkattr = ATTR_CMNEXT_PRIVATESIZE
    };
    struct {
        uint32_t length;
        attribute_set_t returned;
        off_t value;
    } out;
    if (getattrlistat(fd, name, &attrs, &out, sizeof(out),
        FSOPT_NOFOLLOW | FSOPT_ATTR_CMN_EXTENDED) != 0 ||
        !(out.returned.forkattr & ATTR_CMNEXT_PRIVATESIZE))
        return -1;
    *private_bytes = out.value;
    return 0;
}
*/
import "C"

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	blockFlags = C.SF_DATALESS | C.SF_FIRMLINK
	keepFlags  = C.UF_HIDDEN | C.UF_IMMUTABLE | C.SF_IMMUTABLE | C.UF_APPEND | C.SF_APPEND
)

type metadata struct {
	name                                      string
	uid, flags, links                         uint32
	dev                                       int32
	ino                                       uint64
	mtime, ctime, logical, allocated, private int64
	dir, regular, mounted                     bool
	link, unreadable                          bool
}

func openDirectory(path string) (int, error) {
	return syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|C.O_NOFOLLOW_ANY, 0)
}

// Query a single basename relative to the already verified root. A batch of
// N checks must not re-enumerate the entire temporary directory N times.
func current(fd int, name string) (metadata, error) {
	ptr, err := syscall.BytePtrFromString(name)
	var st C.struct_stat
	var private C.int64_t
	if err != nil || C.current_entry(C.int(fd), (*C.char)(unsafe.Pointer(ptr)), &st, &private) != 0 {
		return metadata{}, errChanged
	}
	m := metadata{
		name: name, dev: int32(st.st_dev), ino: uint64(st.st_ino),
		flags: uint32(st.st_flags), uid: uint32(st.st_uid), private: int64(private),
		ctime: int64(st.st_ctimespec.tv_sec)*1e9 + int64(st.st_ctimespec.tv_nsec),
		mtime: int64(st.st_mtimespec.tv_sec)*1e9 + int64(st.st_mtimespec.tv_nsec),
	}
	switch st.st_mode & C.S_IFMT {
	case C.S_IFDIR:
		m.dir = true
	case C.S_IFREG:
		m.regular = true
		m.links, m.logical, m.allocated = uint32(st.st_nlink), int64(st.st_size), int64(st.st_blocks)*512
	default:
		return metadata{}, errChanged
	}
	m.unreadable = st.st_mode&0400 == 0 || m.dir && st.st_mode&0100 == 0
	return m, nil
}

// Unlike a disk usage scanner we must observe *all* types, including
// symlinks, sockets and mount points. Never follow a symbolic link.
var pool = sync.Pool{New: func() any { return new([32 << 10]byte) }}

func enumerate(ctx context.Context, fd int, visit func(metadata) error) error {
	const fields = C.ATTR_CMN_NAME | C.ATTR_CMN_DEVID | C.ATTR_CMN_OBJTYPE | C.ATTR_CMN_MODTIME | C.ATTR_CMN_CHGTIME |
		C.ATTR_CMN_OWNERID | C.ATTR_CMN_FLAGS | C.ATTR_CMN_FILEID
	const permissions = C.ATTR_CMN_ACCESSMASK | C.ATTR_CMN_USERACCESS
	const fileFields = C.ATTR_FILE_LINKCOUNT | C.ATTR_FILE_TOTALSIZE | C.ATTR_FILE_ALLOCSIZE
	buf := pool.Get().(*[32 << 10]byte)
	defer pool.Put(buf)
	u32, u64 := binary.LittleEndian.Uint32, binary.LittleEndian.Uint64
	nanos := func(v []byte) int64 { return int64(u64(v))*1e9 + int64(u64(v[8:])) }
	for ctx.Err() == nil {
		n, err := C.read_temp_dir(C.int(fd), unsafe.Pointer(&buf[0]), C.size_t(len(buf)))
		if n < 0 {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return err
		}
		if n == 0 {
			return nil
		}
		b := buf[:]
		for range int(n) {
			if len(b) < 4 {
				return syscall.EIO
			}
			length := int(u32(b))
			if length < 28 || length > len(b) {
				return syscall.EIO
			}
			r := b[:length]
			b = b[length:]
			if length < 100 || u32(r[24:]) != 0 || u32(r[4:])&fields != fields {
				if err := visit(metadata{}); err != nil {
					return err
				}
				continue
			}
			// Darwin packs these fields at 4-byte alignment. Directory and
			// regular-file attribute sequences are mutually exclusive.
			start := 28 + int(u32(r[28:]))
			end := start + int(u32(r[32:]))
			if end <= start+1 || end > length || r[end-1] != 0 {
				return syscall.EIO
			}
			name := string(r[start : end-1])
			if name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
				return syscall.EIO
			}
			m := metadata{name: name, dev: int32(u32(r[36:])), mtime: nanos(r[44:]), ctime: nanos(r[60:]), uid: u32(r[76:]),
				flags: u32(r[84:]), ino: u64(r[92:]), private: -1}
			switch u32(r[40:]) {
			case C.VLNK:
				m.link = true
			case C.VDIR:
				m.dir = true
				m.mounted = length < 104 || u32(r[12:])&C.ATTR_DIR_MOUNTSTATUS == 0 || u32(r[100:]) != 0
			case C.VREG:
				if length < 120 || u32(r[16:])&fileFields != fileFields {
					if err := visit(metadata{}); err != nil {
						return err
					}
					continue
				}
				m.regular = true
				m.links = u32(r[100:])
				m.logical = int64(u64(r[104:]))
				m.allocated = int64(u64(r[112:]))
				if length >= 128 && u32(r[20:])&C.ATTR_CMNEXT_PRIVATESIZE != 0 {
					m.private = int64(u64(r[120:]))
				}
			}
			mode, access := u32(r[80:]), u32(r[88:])
			m.unreadable = !m.link && (u32(r[4:])&permissions != permissions ||
				mode&0400 == 0 || access&C.R_OK == 0 || m.dir && (mode&0100 == 0 || access&C.X_OK == 0))
			if err := visit(m); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}
