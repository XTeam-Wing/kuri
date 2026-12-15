package advice

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"kuri/internal/scan"
)

// ManualAllowed is a display hint only. The app must additionally call
// ManualFingerprint at preview and immediately before moving a directory.
func ManualAllowed(item Item) bool {
	home, err := os.UserHomeDir()
	return err == nil && ManualAllowedAt(home, item)
}

// ManualAllowedAt is deliberately independent of the normal trash allowlist.
// Only the complete, unchanged catalog root can be proposed, never a suffix
// match, a model name, a client-supplied path or a nested package.
func ManualAllowedAt(home string, item Item) bool {
	if item.Action != "reveal" || item.Risk != "keep" || item.Active != "" ||
		item.Profile != "" && item.Profile != "blocked" || item.ID != id(item.Path) ||
		item.Inode == 0 || item.Files <= 0 || item.Size <= 0 || item.Private < 0 ||
		item.Private > item.Size || item.Unknown != 0 || item.Modified <= 0 ||
		(item.Group != "cache" && item.Group != "ai" && item.Group != "deps") {
		return false
	}
	rel, err := filepath.Rel(home, item.Path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." || filepath.Join(home, rel) != item.Path {
		return false
	}
	for _, c := range catalog() {
		if c.rebuild || c.rel != rel || c.group != item.Group || c.name != item.Name || c.icon != item.Icon {
			continue
		}
		if !validHome(home) || !available(home, item.Path) {
			return false
		}
		info, err := os.Lstat(item.Path)
		if err != nil || !item.SameDirectory(info) || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
			return false
		}
		_, err = os.Lstat(filepath.Join(item.Path, ".git"))
		return os.IsNotExist(err)
	}
	return false
}

var (
	manualChanged = errors.New("目录或文件已变化，请重新扫描并核对")
	manualGit     = errors.New("目录内含 Git 仓库，不能作为应用数据整体移走")
)

// ManualFingerprint compares the original allocation snapshot and privately
// binds each descendant to the permit. No file data or link target is opened.
func ManualFingerprint(ctx context.Context, home string, item Item) ([32]byte, error) {
	var stamp [32]byte
	if err := ctx.Err(); err != nil {
		return stamp, err
	}
	if !ManualAllowedAt(home, item) {
		return stamp, manualChanged
	}
	meta, err := scan.Tree(ctx, item.Path, 0)
	if err != nil || meta.Errors != 0 || !meta.Dir || meta.Device != item.Device || meta.Inode != item.Inode ||
		meta.Size != item.Size || meta.Private != item.Private || meta.Unknown != 0 ||
		meta.Files != item.Files || meta.Modified != item.Modified {
		return stamp, manualChanged
	}
	h := sha256.New()
	if err := fingerprintDirectory(ctx, item.Path, item.Device, item.Inode, h); err != nil {
		return stamp, err
	}
	if !ManualAllowedAt(home, item) {
		return stamp, manualChanged
	}
	h.Sum(stamp[:0])
	return stamp, ctx.Err()
}

func hashMetadata(h hash.Hash, name string, st *syscall.Stat_t) {
	h.Write([]byte(name))
	h.Write([]byte{0})
	var buf [64]byte
	for i, n := range [...]uint64{
		st.Ino, uint64(st.Mode), uint64(st.Size), uint64(st.Blocks),
		uint64(st.Mtimespec.Nano()), uint64(st.Ctimespec.Nano()), uint64(st.Flags), uint64(st.Nlink),
	} {
		binary.LittleEndian.PutUint64(buf[i*8:], n)
	}
	h.Write(buf[:])
}

func fingerprintDirectory(ctx context.Context, path string, dev int32, ino uint64, h hash.Hash) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	const noFollowAny = 0x20000000 // Darwin O_NOFOLLOW_ANY
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|noFollowAny, 0)
	if err != nil {
		return manualChanged
	}
	dir := os.NewFile(uintptr(fd), path)
	defer dir.Close()
	var start syscall.Stat_t
	if syscall.Fstat(fd, &start) != nil || start.Dev != dev || start.Ino != ino || start.Flags&0x40000000 != 0 {
		return manualChanged
	}
	hashMetadata(h, path, &start)
	var head, objects, refs bool
	for {
		entries, err := dir.ReadDir(512)
		if err != nil && err != io.EOF {
			return manualChanged
		}
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			switch strings.ToLower(e.Name()) {
			case ".git":
				return manualGit
			case "head":
				head = true
			case "objects":
				objects = e.IsDir()
			case "refs":
				refs = e.IsDir()
			}
			if head && objects && refs {
				return manualGit
			}
			p := filepath.Join(path, e.Name())
			var st syscall.Stat_t
			if syscall.Lstat(p, &st) != nil || st.Dev != dev || st.Flags&(0x40000000|0x00800000) != 0 {
				return manualChanged
			}
			switch st.Mode & syscall.S_IFMT {
			case syscall.S_IFDIR:
				if err := fingerprintDirectory(ctx, p, dev, st.Ino, h); err != nil {
					return err
				}
			case syscall.S_IFREG, syscall.S_IFLNK:
				// Tool distributions often contain node_modules/.bin symlinks.
				// The link itself moves with its parent, never the destination.
				hashMetadata(h, e.Name(), &st)
			default:
				return manualChanged
			}
		}
		if err == io.EOF {
			break
		}
	}
	var end syscall.Stat_t
	if syscall.Lstat(path, &end) != nil || end.Dev != dev || end.Ino != ino ||
		end.Mtimespec != start.Mtimespec || end.Ctimespec != start.Ctimespec {
		return manualChanged
	}
	return nil
}
