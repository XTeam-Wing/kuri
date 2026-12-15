//go:build darwin

// Package removal verifies and permanently unlinks explicitly selected local
// filesystem entries. It does not select candidates or authorize requests.
package removal

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// ErrChanged marks an untrusted target or a stale review.
var ErrChanged = errors.New("目录、文件或权限已变化，或包含需保护的项目")

// ErrPartial means that the walk stopped after removing at least one entry.
var ErrPartial = errors.New("目录核对或删除中断，部分内容可能已永久删除，请重新扫描")

// Keep the parent descriptor open from verification through the final
// removal. Bind its inode too, even if a target was moved into a new parent.
func (w *walker) inspect(mounts []string, expected *[32]byte, finalCheck func() error) ([32]byte, error) {
	var stamp [32]byte
	path := w.path
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || w.inode == 0 {
		return stamp, ErrChanged
	}
	parent := filepath.Dir(path)
	if parent == "/" || !clearOfMounts(path, mounts) {
		return stamp, ErrChanged
	}
	const noFollowAny = 0x20000000
	fd, err := syscall.Open(parent, syscall.O_DIRECTORY|syscall.O_RDONLY|syscall.O_CLOEXEC|noFollowAny, 0)
	if err != nil {
		return stamp, ErrChanged
	}
	defer syscall.Close(fd)
	var st syscall.Stat_t
	var fs syscall.Statfs_t
	if syscall.Fstat(fd, &st) != nil || syscall.Fstatfs(fd, &fs) != nil || fs.Flags&0x1000 == 0 || st.Dev != w.device ||
		(st.Uid != uint32(os.Getuid()) && !(w.sharedTemp && parent == "/private/tmp" && st.Uid == 0 && st.Mode&syscall.S_ISVTX != 0)) {
		return stamp, ErrChanged
	}
	dir, err := os.OpenRoot(parent)
	if err != nil {
		return stamp, ErrChanged
	}
	defer dir.Close()
	info, err := dir.Stat(".")
	if err != nil || info.Sys().(*syscall.Stat_t).Ino != st.Ino || info.Sys().(*syscall.Stat_t).Dev != st.Dev {
		return stamp, ErrChanged
	}
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], st.Ino)
	w.hash.Write(buf[:])
	root, err := w.read(dir, filepath.Base(path), 0)
	if err != nil {
		return stamp, err
	}
	w.hash.Sum(stamp[:0])

	if root.meta.ino != w.inode || root.isDir() != w.dir {
		return stamp, ErrChanged
	}
	if expected == nil {
		return stamp, nil
	}
	if stamp != *expected || finalCheck == nil || !w.record {
		return stamp, ErrChanged
	}
	// A large cache can take time to enumerate. Check file identity and Git
	// state after that walk, while still holding the parent descriptor.
	if err := finalCheck(); err != nil {
		return stamp, err
	}
	currentMounts, err := readMounts()
	if err != nil || !clearOfMounts(path, currentMounts) {
		return stamp, ErrChanged
	}
	if resolved, err := filepath.EvalSymlinks(parent); err != nil || resolved != parent {
		return stamp, ErrChanged
	}
	if current, err := os.Lstat(parent); err != nil || !os.SameFile(current, info) {
		return stamp, ErrChanged
	}
	started := false
	if err := w.remove(&root, dir, &started); err != nil {
		if started {
			return stamp, ErrPartial
		}
		return stamp, err
	}
	return stamp, nil
}
