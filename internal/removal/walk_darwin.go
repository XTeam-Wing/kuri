//go:build darwin

package removal

import (
	"context"
	"encoding/binary"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// The permissions and timestamps cover in-place rewrites (including a reset
// mtime), while link count and ownership changes invalidate the whole root.
type metadata struct {
	ino                        uint64
	mtime, ctime, size, blocks int64
	flags                      uint32
	mode, links                uint16
}

func readMetadata(info os.FileInfo, device int32, force bool) (metadata, error) {
	if info == nil || (!info.IsDir() && !info.Mode().IsRegular() && !(force && info.Mode()&os.ModeSymlink != 0)) {
		return metadata{}, ErrChanged
	}
	st := info.Sys().(*syscall.Stat_t)
	// Neither mode accepts dataless, firmlink, immutable or append-only entries.
	if st.Dev != device || st.Ino == 0 || st.Uid != uint32(os.Getuid()) || st.Flags&(0x40000000|0x00800000|0x60006) != 0 || st.Nlink == 0 ||
		(!force && (st.Flags&0x8000 != 0 || !info.IsDir() && st.Nlink != 1)) {
		return metadata{}, ErrChanged
	}
	return metadata{st.Ino, st.Mtimespec.Nano(), st.Ctimespec.Nano(), st.Size, st.Blocks, st.Flags, st.Mode, st.Nlink}, nil
}

type node struct {
	name     string
	meta     metadata
	children []node
}

func (n *node) isDir() bool { return n.meta.mode&syscall.S_IFMT == syscall.S_IFDIR }

type walker struct {
	Target
	checkout  bool // only the top-level .git pointer of a registered worktree
	force     bool
	aliases   map[uint64]metadata
	ctx       context.Context
	hash      hash.Hash
	remaining int
	record    bool
	sharded   bool
}

// Every filesystem operation relative to an open root uses a single name.
// Verify each opened directory against its pre-open identity before descent.
func (w *walker) read(dir *os.Root, name string, depth int) (node, error) {
	var entry node
	if err := w.ctx.Err(); err != nil {
		return entry, err
	}
	w.remaining--
	// A typical Go build cache has hundreds of thousands of hash names.
	// Avoid regex processing only for the exact compiler key grammar.
	compilerKey := w.sharded && depth == 2 && compilerOutput(filepath.Base(dir.Name()), name)
	dbShard := w.sharded && depth == 1 && name == "db"
	trivy := w.trivy && (name == "trivy.db" && depth <= 1 || name == "db" && depth == 0)
	if w.remaining < 0 || depth > 64 || (!w.force && !trivy && !compilerKey && !dbShard && !allowedName(name)) {
		return entry, ErrChanged
	}
	info, err := dir.Lstat(name)
	if err != nil {
		return entry, ErrChanged
	}
	if w.force && strings.EqualFold(name, ".git") && info.Mode()&os.ModeSymlink == 0 {
		if !w.checkout || depth != 1 || !info.Mode().IsRegular() || w.record {
			return entry, ErrChanged
		}
	}
	meta, err := readMetadata(info, w.device, w.force)
	if err != nil {
		return entry, err
	}
	if compilerKey {
		if info.IsDir() && !strings.HasSuffix(name, "-d") || !info.IsDir() && info.Mode().Perm()&0111 != 0 {
			return entry, ErrChanged
		}
	} else if !w.cacheChild(dir, name, depth, info) {
		return entry, ErrChanged
	}
	entry = node{name: name, meta: meta}
	w.hash.Write([]byte(name))
	w.hash.Write([]byte{0})
	var buf [64]byte
	for i, n := range [...]uint64{uint64(depth), meta.ino, uint64(meta.mtime), uint64(meta.ctime), uint64(meta.size), uint64(meta.blocks), uint64(meta.flags), uint64(meta.mode)<<16 | uint64(meta.links)} {
		binary.LittleEndian.PutUint64(buf[i*8:], n)
	}
	w.hash.Write(buf[:])
	if !entry.isDir() {
		return entry, nil
	}
	child, err := dir.OpenRoot(name)
	if err != nil {
		return entry, ErrChanged
	}
	defer child.Close()
	if !w.matches(&entry, child, ".", false) {
		return entry, ErrChanged
	}
	fd, err := child.Open(".")
	if err != nil {
		return entry, ErrChanged
	}
	names, err := fd.Readdirnames(w.remaining + 1)
	fd.Close()
	if err != nil && err != io.EOF || len(names) > w.remaining {
		return entry, ErrChanged
	}
	slices.Sort(names)
	if depth == 0 && w.goBuild && slices.Contains(names, "db") {
		if !fullGoLayout(names) {
			return entry, ErrChanged
		}
		w.sharded = true
	}
	if compilerKey && len(names) != 1 {
		return entry, ErrChanged
	}
	if depth == 0 && w.chrome {
		// Chromium's legacy block-file layout uses four data files and
		// one index. The f_****** files alone do not identify a cache.
		for _, key := range []string{"index", "data_0", "data_1", "data_2", "data_3"} {
			if _, ok := slices.BinarySearch(names, key); !ok {
				return entry, ErrChanged
			}
		}
	}
	if w.record {
		entry.children = make([]node, 0, len(names))
	}
	for _, leaf := range names {
		branch, err := w.read(child, leaf, depth+1)
		if err != nil {
			return entry, err
		}
		if w.record {
			entry.children = append(entry.children, branch)
		}
	}
	if !w.matches(&entry, dir, name, false) {
		return entry, ErrChanged
	}
	return entry, nil
}

func (w *walker) matches(n *node, dir *os.Root, name string, emptied bool) bool {
	info, err := dir.Lstat(name)
	if err != nil {
		return false
	}
	got, err := readMetadata(info, w.device, w.force)
	if err != nil {
		return false
	}
	if emptied {
		// Our own successful unlinks change the directory timestamps and
		// link count. A non-empty directory still cannot be removed.
		return n.isDir() && got.ino == n.meta.ino && got.mode == n.meta.mode && got.flags == n.meta.flags
	}
	if updated, ok := w.aliases[n.meta.ino]; ok {
		return got == updated
	}
	return got == n.meta
}

func (w *walker) remove(n *node, dir *os.Root, started *bool) error {
	ctx := w.ctx
	if err := ctx.Err(); err != nil {
		return err
	}
	if n.isDir() {
		if !w.matches(n, dir, n.name, false) {
			return ErrChanged
		}
		child, err := dir.OpenRoot(n.name)
		if err != nil {
			return ErrChanged
		}
		defer child.Close()
		if !w.matches(n, child, ".", false) {
			return ErrChanged
		}
		for i := range n.children {
			if err := w.remove(&n.children[i], child, started); err != nil {
				return err
			}
		}
	}
	if !w.matches(n, dir, n.name, len(n.children) > 0) || ctx.Err() != nil {
		return ErrChanged
	}
	if w.force && !n.isDir() && n.meta.links > 1 {
		return w.removeHardLink(dir, n, started)
	}
	// Never recurse into unreviewed content. Remove can only unlink this
	// single named file or an already-empty directory relative to dir.
	if err := dir.Remove(n.name); err != nil {
		return ErrChanged
	}
	*started = true
	return nil
}
