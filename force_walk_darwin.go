//go:build darwin

package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"kuri/internal/advice"
)

// forceWalk is reserved for a single, explicitly confirmed scan target.
// The caller resolves the item from the local scan, never a supplied path.
// Preview and execution use the same descriptor-relative traversal. Neither
// reads file contents nor follows a symlink to determine what to remove.
func forceWalk(ctx context.Context, home string, item advice.Item, expected *[32]byte) ([32]byte, error) {
	var empty [32]byte
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if !filepath.IsAbs(home) || home == "/" || filepath.Clean(home) != home || filepath.Clean(item.Path) != item.Path || item.Inode == 0 {
		return empty, errDeleteChanged
	}
	if resolved, err := filepath.EvalSymlinks(home); err != nil || resolved != home {
		return empty, errDeleteChanged
	}
	rel, err := filepath.Rel(home, item.Path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) || filepath.Join(home, rel) != item.Path {
		return empty, errDeleteChanged
	}
	mounts, err := deleteMounts()
	if err != nil || !clearOfMounts(item.Path, mounts) {
		return empty, errDeleteChanged
	}
	guard := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		parent := home
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			info, err := os.Lstat(parent)
			if err != nil || !info.IsDir() || info.Mode().Perm()&0002 != 0 {
				return errDeleteChanged
			}
			if _, err := entryMetadata(info, item.Device, true); err != nil {
				return err
			}
			parent = filepath.Join(parent, part)
		}
		info, err := os.Lstat(item.Path)
		if err != nil || !item.SameDirectory(info) {
			return errDeleteChanged
		}
		return ctx.Err()
	}
	if err := guard(); err != nil {
		return empty, err
	}
	w := deleteWalk{ctx: ctx, device: item.Device, hash: sha256.New(), remaining: 1_000_000, record: expected != nil, force: true, checkout: item.Group == "worktree" && item.Icon == "git"}
	w.hash.Write([]byte("manual-directory\x00" + item.Path + "\x00"))
	var device [4]byte
	binary.LittleEndian.PutUint32(device[:], uint32(item.Device))
	w.hash.Write(device[:])
	return w.inspect(item.Path, autoIdentity{item.Device, item.Inode}, true, false, mounts, expected, guard)
}

// Unlinking one alias updates nlink and ctime for every other alias. Keep
// the exact post-unlink identity so later names in this same tree still get
// a full metadata check. Names outside the tree are never looked up.
func (w *deleteWalk) removeHardLink(dir *os.Root, n *deleteNode, started *bool) error {
	before := n.meta
	if prev, ok := w.aliases[before.ino]; ok {
		before = prev
	}
	f, err := dir.OpenFile(n.name, syscall.O_SYMLINK|syscall.O_NONBLOCK|syscall.O_EVTONLY, 0)
	if err != nil {
		return errDeleteChanged
	}
	defer f.Close()
	stat := func() (deleteMeta, error) {
		info, err := f.Stat()
		if err != nil {
			return deleteMeta{}, errDeleteChanged
		}
		return entryMetadata(info, w.device, true)
	}
	if now, err := stat(); err != nil || now != before || !w.matches(n, dir, n.name, false) || w.ctx.Err() != nil {
		return errDeleteChanged
	}
	if err := dir.Remove(n.name); err != nil {
		return errDeleteChanged
	}
	*started = true
	if before.links == 1 {
		return nil
	}
	after, err := stat()
	if err != nil {
		return errDeleteChanged
	}
	before.links--
	before.ctime = after.ctime
	if after != before {
		return errDeleteChanged
	}
	if w.aliases == nil {
		w.aliases = make(map[uint64]deleteMeta)
	}
	w.aliases[before.ino] = after
	return nil
}
