//go:build darwin

package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"kuri/internal/advice"
	"kuri/internal/scan"
	"kuri/internal/tempfiles"
)

// Permanent cleanup has stricter requirements than a recoverable move. An
// approved root is not a wildcard: every child is bound to the preview.
// Nothing outside this file receives a recursive deletion primitive.
var errDeleteChanged = errors.New("目录、文件或权限已变化，或包含需保护的项目")
var errDeletePartial = errors.New("目录核对或删除中断，部分内容可能已永久删除，请重新扫描")

var protectedDeleteName = regexp.MustCompile(`(?i)password|passwd|secret|token|credential|private|cookie|session|keychain|keystore|wallet|certificate|vault|backup|back[-_ ]?up|database|sqlite|conversation|transcript|history|密钥|密码|凭据|隐私|证书|备份|会话|数据库|(^|[._ -])(auth|keys?|id_rsa|id_ed25519|api[-_ ]?key|env|ssh|gpg|pgp|pem|pfx|p12|crt|cer|jks|kdbx|git|svn|hg|settings|profile|config|cfg|plist|ini|sql|db3?|dump|bak|docx?|xlsx?|pptx?|pdf|pages|numbers|keynote|csv|photoslibrary|kdb)([._ -]|$)`)

func deleteName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") || strings.ContainsAny(name, "/\\:") ||
		!utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return false
	}
	return !protectedDeleteName.MatchString(name)
}

// Ordinary tool caches are a special case. Do not infer that an arbitrary
// document, source checkout or project manifest is disposable from its parent.
var projectMarker = regexp.MustCompile(`(?i)^(?:readme(?:[._ -].*)?|license(?:[._ -].*)?|dockerfile(?:[.-].*)?|makefile|gemfile|jenkinsfile|head|objects|refs|go\.(?:mod|sum|work)|package(?:-lock)?\.json|pyproject\.toml|cargo\.(?:toml|lock)|requirements.*\.txt|tsconfig.*\.json|src|source|sources|workspace|node_modules|vendor|testdata|documents|notes|drafts?)$`)
var cacheLeaf = regexp.MustCompile(`(?i)^(?:[a-f0-9]{8,128}(?:[-_][a-z0-9]+)?|(?:index|data|cache|payload|blob|chunk|entry|metadata)(?:[-_][a-z0-9]+)?|[a-z0-9][a-z0-9_ .@+-]*\.(?:cache|bin|tmp|part|dat|o|obj|pcm|gch|pyc|pyo|crx|pkg|dmg|whl|deb|rpm|profraw|profdata|class|rlib|body))$`)
var chromeBlock = regexp.MustCompile(`^(index|data_[0-3]|f_[a-f0-9]{6})$`)
var compilerProgram = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,120}(\.test)?$`)

func lowerHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// The directory entries are unique. Besides cmd/go's two metadata files,
// all 256 two-digit shard names must be present before "db" may be a shard.
// Each metadata file and shard is independently verified during traversal.
func fullGoLayout(names []string) bool {
	if len(names) != 258 || !slices.Contains(names, "README") || !slices.Contains(names, "trim.txt") {
		return false
	}
	for _, name := range names {
		if name != "README" && name != "trim.txt" && !(len(name) == 2 && lowerHex(name)) {
			return false
		}
	}
	return true
}

func compilerOutput(bucket, name string) bool {
	return len(name) == 66 && name[:2] == bucket && (name[64:] == "-d" || name[64:] == "-a") && lowerHex(name[:64])
}

// The only content probe is cmd/go's exact 218-byte generated README.
// Open nonblocking with O_NOFOLLOW_ANY to reject a symlink at any level,
// and verify the opened inode before reading. Retain no text or checksum.
func isToolReadme(dir *os.Root, expected os.FileInfo, device int32) bool {
	const known = "a3262e677c9d569d3fa9da7a2255f4584dc7e81409952ce924e9073a1df48fc7"
	const noFollowAny = 0x20000000
	path := filepath.Join(dir.Name(), "README")
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NONBLOCK|noFollowAny, 0)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	before, err := deleteMetadata(expected, device)
	if err != nil || before.size != 218 || !expected.Mode().IsRegular() {
		return false
	}
	matches := func() bool {
		now, err := f.Stat()
		if err != nil {
			return false
		}
		got, err := deleteMetadata(now, device)
		return err == nil && got == before
	}
	if !matches() {
		return false
	}
	var text [218]byte
	defer clear(text[:])
	if _, err := io.ReadFull(f, text[:]); err != nil || !matches() {
		return false
	}
	digest := sha256.Sum256(text[:])
	return hex.EncodeToString(digest[:]) == known
}

func (w *deleteWalk) cacheChild(dir *os.Root, name string, depth int, info os.FileInfo) bool {
	if !w.cache || depth == 0 {
		return true
	}
	if w.chrome {
		return depth == 1 && info.Mode().IsRegular() && info.Mode().Perm()&0111 == 0 && chromeBlock.MatchString(name)
	}
	if w.sharded {
		switch depth {
		case 1:
			if len(name) == 2 {
				return info.IsDir()
			}
			if !info.Mode().IsRegular() {
				return false
			}
		case 3:
			// cmd/go PutExecutable uses a -d directory with exactly one
			// executable. Never grant the generic cache leaf exception here.
			mode := info.Mode().Perm()
			return info.Mode().IsRegular() && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0 &&
				(mode == 0755 || mode == 0750 || mode == 0700) && info.Size() >= 1_000_000 &&
				compilerProgram.MatchString(name) && !projectMarker.MatchString(name)
		default:
			return false
		}
	}
	if w.goBuild && depth == 1 && info.Mode().IsRegular() {
		// cmd/go creates README and trim.txt itself. Restrict these metadata
		// exceptions to the exact root and the expected cache layout.
		switch name {
		case "README":
			if info.Size() != 218 {
				return false
			}
			for _, d := range []string{"00", "7f", "ff"} {
				fi, err := dir.Lstat(d)
				if err != nil || !fi.IsDir() {
					return false
				}
			}
			trim, err := dir.Lstat("trim.txt")
			return err == nil && trim.Mode().IsRegular() && trim.Size() <= 32 && isToolReadme(dir, info, w.device)
		case "trim.txt":
			return info.Size() <= 32
		}
	}
	if projectMarker.MatchString(name) {
		return false
	}
	if info.IsDir() {
		return true
	}
	if w.trivy && depth == 1 && (name == "trivy.db" || name == "metadata.json") {
		return true
	}
	return cacheLeaf.MatchString(name)
}

// Device numbers alone cannot detect every mount. Check the nonblocking
// Darwin mount table, including mountpoints on the same backing device.
func deleteMounts() ([]string, error) {
	const nowait = 2
	n, err := syscall.Getfsstat(nil, nowait)
	if err != nil {
		return nil, errDeleteChanged
	}
	list := make([]syscall.Statfs_t, n+8)
	n, err = syscall.Getfsstat(list, nowait)
	if err != nil || n >= len(list) {
		return nil, errDeleteChanged
	}
	paths := make([]string, 0, n)
	for _, entry := range list[:n] {
		var b strings.Builder
		for _, c := range entry.Mntonname {
			if c == 0 {
				break
			}
			b.WriteByte(byte(c))
		}
		path := strings.TrimPrefix(b.String(), "/System/Volumes/Data")
		if path != "" && path != "/" {
			paths = append(paths, strings.ToLower(path))
		}
	}
	return paths, nil
}

func clearOfMounts(path string, mounts []string) bool {
	path = strings.ToLower(path) + "/"
	for _, m := range mounts {
		if strings.HasPrefix(path, m+"/") || strings.HasPrefix(m+"/", path) {
			return false
		}
	}
	return true
}

// The permissions and timestamps cover in-place rewrites (including a reset
// mtime), while link count and ownership changes invalidate the whole root.
type deleteMeta struct {
	ino                        uint64
	mtime, ctime, size, blocks int64
	flags                      uint32
	mode, links                uint16
}

func deleteMetadata(info os.FileInfo, device int32) (deleteMeta, error) {
	return entryMetadata(info, device, false)
}

func entryMetadata(info os.FileInfo, device int32, force bool) (deleteMeta, error) {
	if info == nil || (!info.IsDir() && !info.Mode().IsRegular() && !(force && info.Mode()&os.ModeSymlink != 0)) {
		return deleteMeta{}, errDeleteChanged
	}
	st := info.Sys().(*syscall.Stat_t)
	// Neither mode accepts dataless, firmlink, immutable or append-only entries.
	if st.Dev != device || st.Ino == 0 || st.Uid != uint32(os.Getuid()) || st.Flags&(0x40000000|0x00800000|0x60006) != 0 || st.Nlink == 0 ||
		(!force && (st.Flags&0x8000 != 0 || !info.IsDir() && st.Nlink != 1)) {
		return deleteMeta{}, errDeleteChanged
	}
	return deleteMeta{st.Ino, st.Mtimespec.Nano(), st.Ctimespec.Nano(), st.Size, st.Blocks, st.Flags, st.Mode, st.Nlink}, nil
}

type deleteNode struct {
	name     string
	meta     deleteMeta
	children []deleteNode
}

func (n *deleteNode) isDir() bool { return n.meta.mode&syscall.S_IFMT == syscall.S_IFDIR }

type deleteWalk struct {
	checkout  bool // only the top-level .git pointer of a registered worktree
	force     bool
	aliases   map[uint64]deleteMeta
	ctx       context.Context
	device    int32
	hash      hash.Hash
	remaining int
	record    bool
	trivy     bool
	cache     bool
	goBuild   bool
	sharded   bool
	chrome    bool
}

// Every filesystem operation relative to an open root uses a single name.
// Verify each opened directory against its pre-open identity before descent.
func (w *deleteWalk) read(dir *os.Root, name string, depth int) (deleteNode, error) {
	var node deleteNode
	if err := w.ctx.Err(); err != nil {
		return node, err
	}
	w.remaining--
	// A typical Go build cache has hundreds of thousands of hash names.
	// Avoid regex processing only for the exact compiler key grammar.
	compilerKey := w.sharded && depth == 2 && compilerOutput(filepath.Base(dir.Name()), name)
	dbShard := w.sharded && depth == 1 && name == "db"
	trivy := w.trivy && (name == "trivy.db" && depth <= 1 || name == "db" && depth == 0)
	if w.remaining < 0 || depth > 64 || (!w.force && !trivy && !compilerKey && !dbShard && !deleteName(name)) {
		return node, errDeleteChanged
	}
	info, err := dir.Lstat(name)
	if err != nil {
		return node, errDeleteChanged
	}
	if w.force && strings.EqualFold(name, ".git") && info.Mode()&os.ModeSymlink == 0 {
		if !w.checkout || depth != 1 || !info.Mode().IsRegular() || w.record {
			return node, errDeleteChanged
		}
	}
	meta, err := entryMetadata(info, w.device, w.force)
	if err != nil {
		return node, err
	}
	if compilerKey {
		if info.IsDir() && !strings.HasSuffix(name, "-d") || !info.IsDir() && info.Mode().Perm()&0111 != 0 {
			return node, errDeleteChanged
		}
	} else if !w.cacheChild(dir, name, depth, info) {
		return node, errDeleteChanged
	}
	node = deleteNode{name: name, meta: meta}
	w.hash.Write([]byte(name))
	w.hash.Write([]byte{0})
	var buf [64]byte
	for i, n := range [...]uint64{uint64(depth), meta.ino, uint64(meta.mtime), uint64(meta.ctime), uint64(meta.size), uint64(meta.blocks), uint64(meta.flags), uint64(meta.mode)<<16 | uint64(meta.links)} {
		binary.LittleEndian.PutUint64(buf[i*8:], n)
	}
	w.hash.Write(buf[:])
	if !node.isDir() {
		return node, nil
	}
	child, err := dir.OpenRoot(name)
	if err != nil {
		return node, errDeleteChanged
	}
	defer child.Close()
	if !w.matches(&node, child, ".", false) {
		return node, errDeleteChanged
	}
	fd, err := child.Open(".")
	if err != nil {
		return node, errDeleteChanged
	}
	names, err := fd.Readdirnames(w.remaining + 1)
	fd.Close()
	if err != nil && err != io.EOF || len(names) > w.remaining {
		return node, errDeleteChanged
	}
	slices.Sort(names)
	if depth == 0 && w.goBuild && slices.Contains(names, "db") {
		if !fullGoLayout(names) {
			return node, errDeleteChanged
		}
		w.sharded = true
	}
	if compilerKey && len(names) != 1 {
		return node, errDeleteChanged
	}
	if depth == 0 && w.chrome {
		// Chromium's legacy block-file layout uses four data files and
		// one index. The f_****** files alone do not identify a cache.
		for _, key := range []string{"index", "data_0", "data_1", "data_2", "data_3"} {
			if _, ok := slices.BinarySearch(names, key); !ok {
				return node, errDeleteChanged
			}
		}
	}
	if w.record {
		node.children = make([]deleteNode, 0, len(names))
	}
	for _, leaf := range names {
		branch, err := w.read(child, leaf, depth+1)
		if err != nil {
			return node, err
		}
		if w.record {
			node.children = append(node.children, branch)
		}
	}
	if !w.matches(&node, dir, name, false) {
		return node, errDeleteChanged
	}
	return node, nil
}

func (w *deleteWalk) matches(n *deleteNode, dir *os.Root, name string, emptied bool) bool {
	info, err := dir.Lstat(name)
	if err != nil {
		return false
	}
	got, err := entryMetadata(info, w.device, w.force)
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

func (w *deleteWalk) remove(n *deleteNode, dir *os.Root, started *bool) error {
	ctx := w.ctx
	if err := ctx.Err(); err != nil {
		return err
	}
	if n.isDir() {
		if !w.matches(n, dir, n.name, false) {
			return errDeleteChanged
		}
		child, err := dir.OpenRoot(n.name)
		if err != nil {
			return errDeleteChanged
		}
		defer child.Close()
		if !w.matches(n, child, ".", false) {
			return errDeleteChanged
		}
		for i := range n.children {
			if err := w.remove(&n.children[i], child, started); err != nil {
				return err
			}
		}
	}
	if !w.matches(n, dir, n.name, len(n.children) > 0) || ctx.Err() != nil {
		return errDeleteChanged
	}
	if w.force && !n.isDir() && n.meta.links > 1 {
		return w.removeHardLink(dir, n, started)
	}
	// Never recurse into unreviewed content. Remove can only unlink this
	// single named file or an already-empty directory relative to dir.
	if err := dir.Remove(n.name); err != nil {
		return errDeleteChanged
	}
	*started = true
	return nil
}

func inspectDelete(ctx context.Context, home string, s autoSource, mounts []string, finalCheck func() error) ([32]byte, error) {
	c := s.candidate()
	id := s.identity()
	w := deleteWalk{ctx: ctx, device: id.device, hash: sha256.New(), remaining: 1_000_000, record: finalCheck != nil,
		cache: s.temp == nil && s.file == nil, goBuild: c.Path == filepath.Join(home, "Library/Caches/go-build"),
		trivy: c.Path == filepath.Join(home, "Library/Caches/trivy/db") || s.file != nil && s.file.Kind == "工具缓存" && filepath.Base(c.Path) == "trivy.db"}
	if w.cache && s.item.Group == "cache" {
		chromeRoot := filepath.Join(home, "Library/Application Support/Google/Chrome")
		w.chrome = c.Path == filepath.Join(chromeRoot, "GraphiteDawnCache") || c.Path == filepath.Join(chromeRoot, "Default/DawnWebGPUCache")
	}
	wantDir := s.file == nil && (s.temp == nil || s.temp.Dir)
	var expected *[32]byte
	if finalCheck != nil {
		expected = &s.stamp
	}
	return w.inspect(c.Path, id, wantDir, s.temp != nil, mounts, expected, finalCheck)
}

// Keep the parent descriptor open from verification through the final
// removal. Bind its inode too, even if a target was moved into a new parent.
func (w *deleteWalk) inspect(path string, id autoIdentity, wantDir, sharedTemp bool, mounts []string, expected *[32]byte, finalCheck func() error) ([32]byte, error) {
	var stamp [32]byte
	parent := filepath.Dir(path)
	if parent == "/" || !clearOfMounts(path, mounts) {
		return stamp, errDeleteChanged
	}
	const noFollowAny = 0x20000000
	fd, err := syscall.Open(parent, syscall.O_DIRECTORY|syscall.O_RDONLY|syscall.O_CLOEXEC|noFollowAny, 0)
	if err != nil {
		return stamp, errDeleteChanged
	}
	defer syscall.Close(fd)
	var st syscall.Stat_t
	var fs syscall.Statfs_t
	if syscall.Fstat(fd, &st) != nil || syscall.Fstatfs(fd, &fs) != nil || fs.Flags&0x1000 == 0 || st.Dev != id.device ||
		(st.Uid != uint32(os.Getuid()) && !(sharedTemp && parent == "/private/tmp" && st.Uid == 0 && st.Mode&syscall.S_ISVTX != 0)) {
		return stamp, errDeleteChanged
	}
	dir, err := os.OpenRoot(parent)
	if err != nil {
		return stamp, errDeleteChanged
	}
	defer dir.Close()
	info, err := dir.Stat(".")
	if err != nil || info.Sys().(*syscall.Stat_t).Ino != st.Ino || info.Sys().(*syscall.Stat_t).Dev != st.Dev {
		return stamp, errDeleteChanged
	}
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], st.Ino)
	w.hash.Write(buf[:])
	node, err := w.read(dir, filepath.Base(path), 0)
	if err != nil {
		return stamp, err
	}
	w.hash.Sum(stamp[:0])

	if node.meta.ino != id.inode || node.isDir() != wantDir {
		return stamp, errDeleteChanged
	}
	if expected == nil {
		return stamp, nil
	}
	if stamp != *expected || finalCheck == nil || !w.record {
		return stamp, errDeleteChanged
	}
	// A large cache can take time to enumerate. Check file identity and Git
	// state after that walk, while still holding the parent descriptor.
	if err := finalCheck(); err != nil {
		return stamp, err
	}
	currentMounts, err := deleteMounts()
	if err != nil || !clearOfMounts(path, currentMounts) {
		return stamp, errDeleteChanged
	}
	if resolved, err := filepath.EvalSymlinks(parent); err != nil || resolved != parent {
		return stamp, errDeleteChanged
	}
	if current, err := os.Lstat(parent); err != nil || !os.SameFile(current, info) {
		return stamp, errDeleteChanged
	}
	started := false
	if err := w.remove(&node, dir, &started); err != nil {
		if started {
			return stamp, errDeletePartial
		}
		return stamp, err
	}
	return stamp, nil
}

func (p *autoPlan) bindDeletes(ctx context.Context, home string) error {
	mounts, err := deleteMounts()
	if err != nil {
		return err
	}
	kept := p.Items[:0]
	for _, row := range p.Items {
		if err := ctx.Err(); err != nil {
			return err
		}
		s := p.sources[row.ID]
		stamp, err := inspectDelete(ctx, home, s, mounts, nil)
		if err != nil {
			delete(p.sources, row.ID)
			p.Omitted++
			continue
		}
		s.stamp = stamp
		p.sources[row.ID] = s
		kept = append(kept, row)
	}
	p.Items = kept
	return ctx.Err()
}

func (a *app) deleteAutoSource(ctx context.Context, s autoSource, roots []tempfiles.Root) (receipt, error) {
	c := s.candidate()
	rec := receipt{ID: randomID(), Path: c.Path, Name: c.Name, Size: c.Size, Private: c.Private, Inode: s.identity().inode, Permanent: true}
	switch {
	case s.temp != nil:
		t := s.temp
		if err := tempfiles.Check(ctx, roots, *t); err != nil || !sameTemp(*t) {
			return receipt{}, staleGroup
		}
		rec.Temporary, rec.Artifact, rec.Name = true, !t.Dir, "临时项 · "+c.Name
	case s.file != nil:
		// A single file needs no subtree scan. Revalidate its Git binding
		// and Codex session in the final check below, immediately before unlink.
		rec.Artifact, rec.Name = true, "工作树产物 · "+c.Name
	default:
		item := *s.item
		if !autoCache(item) || advice.Check(ctx, a.home, item) != nil {
			return receipt{}, staleAuto
		}
		meta, err := scan.Tree(ctx, item.Path, 0)
		if err != nil || !meta.Dir || meta.Device != item.Device || meta.Inode != item.Inode || meta.Errors != 0 ||
			meta.Size != item.Size || meta.Private != item.Private || meta.Unknown != 0 || meta.Files != item.Files || meta.Modified != item.Modified {
			return receipt{}, errDeleteChanged
		}
		if err := a.recheck(ctx, item); err != nil {
			return receipt{}, err
		}
		if err := advice.Check(ctx, a.home, item); err != nil {
			return receipt{}, err
		}
	}
	mounts, err := deleteMounts()
	if err != nil {
		return receipt{}, err
	}
	finalCheck := func() error {
		switch {
		case s.temp != nil:
			if err := tempfiles.Check(ctx, roots, *s.temp); err != nil || !sameTemp(*s.temp) {
				return staleGroup
			}
		case s.file != nil:
			if err := a.checkSession(ctx, *s.item, s.item.Path); err != nil {
				return err
			}
			if err := advice.RecheckArtifact(ctx, a.home, *s.item, *s.file); err != nil {
				return err
			}
		default:
			if err := a.recheck(ctx, *s.item); err != nil {
				return err
			}
			if err := advice.Check(ctx, a.home, *s.item); err != nil {
				return err
			}
		}
		a.mu.Lock()
		stop := a.artifactRun.Stopping
		a.mu.Unlock()
		if stop {
			return errors.New("已停止，本项未删除")
		}
		return ctx.Err()
	}
	if _, err := inspectDelete(ctx, a.home, s, mounts, finalCheck); err != nil {
		return receipt{}, err
	}
	rec.When = time.Now().Unix()
	return rec, nil
}
