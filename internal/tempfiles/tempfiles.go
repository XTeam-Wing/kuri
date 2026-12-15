// Package tempfiles inventories temporary directories. It never reads a data
// fork, removes a file, or decides whether a process is actively using one.
package tempfiles

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Root struct{ Path, Label string }

type Entry struct {
	ID, Path, Kind, Reason                  string
	Size, Private, Unknown, Files, Modified int64
	Dir, Eligible, Empty, Manual            bool
	Caution, Purpose                        string
	Device                                  int32
	Inode                                   uint64
	hasLogs                                 bool
	stamp                                   [32]byte
}

var (
	errRoot    = errors.New("无法验证本地临时目录")
	errChanged = errors.New("临时项目已变化或不符合条件，请重新扫描")
	tempPath   = regexp.MustCompile(`^/private/var/folders/[a-zA-Z0-9_-]{2}/[a-zA-Z0-9_-]{8,}/T$`)
)

func canonical(p string) string {
	// /var is the Darwin alias also used by testing.T.TempDir.
	if strings.HasPrefix(p, "/var/folders/") {
		return "/private" + p
	}
	return p
}

// Roots ignores TMPDIR, including when launching getconf. Never resolve an
// arbitrary path through a symlink or treat the whole per-user area as temp.
func Roots() []Root {
	roots := []Root{{Path: "/private/tmp", Label: "/tmp"}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/getconf", "DARWIN_USER_TEMP_DIR")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	out, err := cmd.Output()
	if err != nil {
		return roots
	}
	path := parseUserTemp(string(out))
	if path == "" {
		return roots
	}
	fd, _, err := openRoot(path)
	if err != nil {
		return roots
	}
	syscall.Close(fd)
	return append(roots, Root{Path: path, Label: "用户临时目录"})
}

func parseUserTemp(out string) string {
	path := canonical(strings.TrimSuffix(strings.TrimSuffix(out, "\n"), "/"))
	if !tempPath.MatchString(path) {
		return ""
	}
	return path
}

func openRoot(path string) (int, syscall.Stat_t, error) {
	var st syscall.Stat_t
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return -1, st, errRoot
	}
	fd, err := openDirectory(path)
	if err != nil {
		return -1, st, errRoot
	}
	var fs syscall.Statfs_t
	const local = 0x1000 // MNT_LOCAL
	if syscall.Fstat(fd, &st) != nil || syscall.Fstatfs(fd, &fs) != nil || fs.Flags&local == 0 || st.Flags&blockFlags != 0 ||
		(path == "/private/tmp" && (st.Uid != 0 || st.Mode&syscall.S_ISVTX == 0)) ||
		(path != "/private/tmp" && st.Uid != uint32(os.Getuid())) {
		syscall.Close(fd)
		return -1, st, errRoot
	}
	return fd, st, nil
}

// ValidateRoot reopens a caller-selected trusted root before restoration.
// The caller must choose it from Roots(), never from a client-supplied path.
func ValidateRoot(root Root) bool {
	fd, _, err := openRoot(canonical(root.Path))
	if err != nil {
		return false
	}
	syscall.Close(fd)
	return true
}

type inventory struct {
	ctx  context.Context
	now  time.Time
	uid  uint32
	root string
	st   syscall.Stat_t
}

type audit struct {
	entry    Entry
	newest   int64
	children int
	content  string
	unsafe   bool
	evidence signals
	digest   hash.Hash
}

func (a *audit) add(path string, m metadata) {
	// Bind every name, inode, allocation and nanosecond timestamp to the
	// preview. There is no dependency on the root directory's mtime alone.
	a.digest.Write([]byte(path))
	a.digest.Write([]byte{0})
	var buf [8]byte
	for _, v := range [...]uint64{m.ino, uint64(m.ctime), uint64(m.mtime), uint64(m.logical), uint64(m.allocated), uint64(m.private), uint64(m.flags), uint64(m.links)} {
		binary.LittleEndian.PutUint64(buf[:], v)
		a.digest.Write(buf[:])
	}
	a.newest = max(a.newest, m.mtime)
	if m.flags&keepFlags != 0 || m.unreadable {
		a.evidence |= incomplete
		a.unsafe = true
	}
	if m.link {
		a.evidence |= containsLinks
		a.unsafe = true
	}
	if !m.regular {
		return
	}
	a.entry.Files++
	a.entry.Size += m.allocated
	if m.links > 1 {
		a.evidence |= containsHardLinks
		a.unsafe = true
	} else if m.links == 0 || m.allocated < 0 || m.private < 0 || m.private > m.allocated {
		a.evidence |= incomplete
		a.entry.Unknown += m.allocated
		a.unsafe = true
	} else {
		a.entry.Private += m.private
	}
	kind := fileKind(strings.ToLower(m.name))
	switch kind {
	case system, protected, other:
		if a.entry.Dir {
			a.unsafe = true
		}
	case logs:
		a.entry.hasLogs = true
	}
	if a.content == "" || a.content == logs {
		a.content = kind
	}
}

func (s inventory) allowed(m metadata) bool {
	return s.owned(m) && (m.regular || m.dir)
}

func (s inventory) owned(m metadata) bool {
	return m.name != "" && m.dev == s.st.Dev && m.uid == s.uid && m.ino != 0 && !m.mounted && m.flags&blockFlags == 0
}

func (s inventory) descend(a *audit, path string, m metadata, depth int) error {
	if depth > 32 {
		return errChanged
	}
	fd, err := openDirectory(path)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	match := func() bool {
		var st syscall.Stat_t
		return syscall.Fstat(fd, &st) == nil && st.Ino == m.ino && st.Dev == m.dev && st.Uid == s.uid && st.Flags == m.flags &&
			st.Ctimespec.Nano() == m.ctime && st.Mtimespec.Nano() == m.mtime
	}
	if !match() {
		return errChanged
	}
	var head, objects, refs bool
	err = enumerate(s.ctx, fd, func(child metadata) error {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		a.children++
		a.newest = max(a.newest, child.mtime)
		if !s.owned(child) || !(child.regular || child.dir || child.link) {
			a.evidence |= incomplete
			a.unsafe = true
			return nil
		}
		name := strings.ToLower(child.name)
		switch name {
		case "head":
			head = true
		case "objects":
			objects = objects || child.dir
		case "refs":
			refs = refs || child.dir
		}
		a.evidence |= describeChild(name, child, filepath.Base(path))
		next := filepath.Join(path, child.name)
		a.add(next, child)
		if child.dir {
			if privateName(name) || reserved(name) {
				a.unsafe = true
			}
			if err := s.descend(a, next, child, depth+1); err != nil {
				a.evidence |= incomplete
				a.unsafe = true
			}
		}
		return nil
	})
	if head && objects && refs {
		a.evidence |= repository
		a.unsafe = true
	}
	if err != nil {
		return err
	}
	if !match() {
		return errChanged
	}
	return nil
}

func (s inventory) inspect(m metadata) Entry {
	path := filepath.Join(s.root, m.name)
	h := sha256.Sum256([]byte("temporary\x00" + path))
	a := audit{entry: Entry{ID: hex.EncodeToString(h[:16]), Path: path, Dir: m.dir, Device: m.dev, Inode: m.ino}, digest: sha256.New()}
	var rootID [8]byte
	binary.LittleEndian.PutUint64(rootID[:], s.st.Ino)
	a.digest.Write(rootID[:])
	a.add(path, m)
	if m.dir {
		a.entry.Kind = directoryKind(m.name)
		if err := s.descend(&a, path, m, 0); err != nil {
			a.evidence |= incomplete
			a.unsafe = true
		} else if a.children == 0 && !m.unreadable {
			a.entry.Empty = true
			if dotTemp(m.name) {
				a.entry.Kind = empty
			}
		}
	} else {
		a.entry.Kind = a.content
	}
	a.entry.Modified = time.Unix(0, a.newest).Unix()
	a.digest.Sum(a.entry.stamp[:0])
	if !a.entry.Empty || !dotTemp(m.name) {
		a.evidence |= nameGuards(strings.ToLower(m.name))
	}
	a.entry.decide(s.now, a.newest, a.children, a.content, a.unsafe || a.evidence&forbidden != 0)
	if strings.HasPrefix(m.name, ".") && !a.entry.Eligible {
		a.evidence |= hidden
	}
	a.entry.explain(a.evidence)
	return a.entry
}

func rootList(roots []Root) ([]string, error) {
	paths := make([]string, 0, len(roots))
	for _, r := range roots {
		p := canonical(r.Path)
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" {
			return nil, errRoot
		}
		for _, other := range paths {
			x, y := strings.ToLower(p)+"/", strings.ToLower(other)+"/"
			if strings.HasPrefix(x, y) || strings.HasPrefix(y, x) {
				return nil, errRoot
			}
		}
		paths = append(paths, p)
	}
	return paths, nil
}

// Scan examines ordinary top-level entries for the current user. Only
// Eligible entries may be included in estimates, after separate activity
// checks. Paths come exclusively from the supplied trusted roots.
func Scan(ctx context.Context, roots []Root) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	paths, err := rootList(roots)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var results []Entry
	for _, p := range paths {
		fd, st, err := openRoot(p)
		if err != nil {
			return nil, err
		}
		s := inventory{ctx: ctx, root: p, st: st, uid: uint32(os.Getuid()), now: now}
		queue := make(chan metadata, 128)
		var mu sync.Mutex
		var wg sync.WaitGroup
		for range min(6, runtime.GOMAXPROCS(0)) {
			wg.Go(func() {
				for m := range queue {
					if ctx.Err() != nil {
						return
					}
					e := s.inspect(m)
					mu.Lock()
					results = append(results, e)
					mu.Unlock()
				}
			})
		}
		err = enumerate(ctx, fd, func(m metadata) error {
			if !s.allowed(m) {
				return nil
			}
			select {
			case queue <- m:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		close(queue)
		wg.Wait()
		syscall.Close(fd)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, errRoot
		}
	}
	slices.SortFunc(results, func(a, b Entry) int {
		if a.Size > b.Size {
			return -1
		}
		if a.Size < b.Size {
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return results, nil
}

// Check re-enumerates only this one subtree. A record
// constructed from exported fields alone lacks the original identity stamp.
func Check(ctx context.Context, roots []Root, e Entry) error {
	return check(ctx, roots, e, false)
}

// CheckManual is only for explicitly confirmed, individually reviewed
// directories. It cannot grant eligibility to the regular cleanup path.
func CheckManual(ctx context.Context, roots []Root, e Entry) error {
	return check(ctx, roots, e, true)
}

func check(ctx context.Context, roots []Root, e Entry, manual bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.Eligible == manual || e.Manual != manual || (manual && !e.Dir) ||
		e.Inode == 0 || e.Path != filepath.Clean(e.Path) || e.stamp == [32]byte{} {
		return errChanged
	}
	paths, err := rootList(roots)
	if err != nil {
		return err
	}
	p := filepath.Dir(e.Path)
	if !slices.Contains(paths, p) {
		return errChanged
	}
	fd, st, err := openRoot(p)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	s := inventory{ctx: ctx, root: p, st: st, uid: uint32(os.Getuid()), now: time.Now()}
	m, err := current(fd, filepath.Base(e.Path))
	if err != nil || !s.allowed(m) || m.ino != e.Inode || m.dev != e.Device {
		return errChanged
	}
	result := s.inspect(m)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	after, err := current(fd, m.name)
	if err != nil || after != m || result != e {
		return errChanged
	}
	return nil
}
