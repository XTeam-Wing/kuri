//go:build darwin

package removal

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"kuri/internal/advice"
)

// ForceWalk fingerprints an explicitly selected directory when expected is
// nil. With a matching fingerprint it removes the directory. A registered
// linked checkout may only be fingerprinted here, and must be removed by Git.
// The caller resolves the item from the local scan, never a supplied path.
// Preview and execution use the same descriptor-relative traversal. Neither
// reads file contents nor follows a symlink to determine what to remove.
func ForceWalk(ctx context.Context, home string, item advice.Item, expected *[32]byte) ([32]byte, error) {
	var empty [32]byte
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if !filepath.IsAbs(home) || home == "/" || filepath.Clean(home) != home || filepath.Clean(item.Path) != item.Path || item.Inode == 0 {
		return empty, ErrChanged
	}
	if resolved, err := filepath.EvalSymlinks(home); err != nil || resolved != home {
		return empty, ErrChanged
	}
	rel, err := filepath.Rel(home, item.Path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) || filepath.Join(home, rel) != item.Path {
		return empty, ErrChanged
	}
	mounts, err := readMounts()
	if err != nil || !clearOfMounts(item.Path, mounts) {
		return empty, ErrChanged
	}
	guard := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		parent := home
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			info, err := os.Lstat(parent)
			if err != nil || !info.IsDir() || info.Mode().Perm()&0002 != 0 {
				return ErrChanged
			}
			if _, err := readMetadata(info, item.Device, true); err != nil {
				return err
			}
			parent = filepath.Join(parent, part)
		}
		info, err := os.Lstat(item.Path)
		if err != nil || !item.SameDirectory(info) {
			return ErrChanged
		}
		return ctx.Err()
	}
	if err := guard(); err != nil {
		return empty, err
	}
	t := Target{path: item.Path, device: item.Device, inode: item.Inode, dir: true}
	w := t.walker(ctx, expected != nil)
	w.force = true
	w.checkout = item.Group == "worktree" && item.Icon == "git"
	w.hash.Write([]byte("manual-directory\x00" + item.Path + "\x00"))
	var device [4]byte
	binary.LittleEndian.PutUint32(device[:], uint32(item.Device))
	w.hash.Write(device[:])
	return w.inspect(mounts, expected, guard)
}

// Unlinking one alias updates nlink and ctime for every other alias. Keep
// the exact post-unlink identity so later names in this same tree still get
// a full metadata check. Names outside the tree are never looked up.
func (w *walker) removeHardLink(dir *os.Root, n *node, started *bool) error {
	before := n.meta
	if prev, ok := w.aliases[before.ino]; ok {
		before = prev
	}
	f, err := dir.OpenFile(n.name, syscall.O_SYMLINK|syscall.O_NONBLOCK|syscall.O_EVTONLY, 0)
	if err != nil {
		return ErrChanged
	}
	defer f.Close()
	stat := func() (metadata, error) {
		info, err := f.Stat()
		if err != nil {
			return metadata{}, ErrChanged
		}
		return readMetadata(info, w.device, true)
	}
	if now, err := stat(); err != nil || now != before || !w.matches(n, dir, n.name, false) || w.ctx.Err() != nil {
		return ErrChanged
	}
	if err := dir.Remove(n.name); err != nil {
		return ErrChanged
	}
	*started = true
	if before.links == 1 {
		return nil
	}
	after, err := stat()
	if err != nil {
		return ErrChanged
	}
	before.links--
	before.ctime = after.ctime
	if after != before {
		return ErrChanged
	}
	if w.aliases == nil {
		w.aliases = make(map[uint64]metadata)
	}
	w.aliases[before.ino] = after
	return nil
}
