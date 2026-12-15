//go:build darwin && cgo

// Package scan builds an allocation tree using directory metadata only.
package scan

import (
	"container/heap"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Entry struct {
	Device   int32   `json:"-"`
	Inode    uint64  `json:"-"`
	Path     string  `json:"path"`
	Name     string  `json:"name"`
	Dir      bool    `json:"dir"`
	Size     int64   `json:"size"`
	Private  int64   `json:"private"`
	Unknown  int64   `json:"unknown"`
	Files    int64   `json:"files"`
	Modified int64   `json:"modified"`
	Errors   int     `json:"errors"`
	Children []Entry `json:"children,omitempty"`
}

type scanner struct {
	ctx     context.Context
	dev     int32
	kiri    string
	workers chan struct{}
	root    string
	skip    func(string) bool
	emit    func(Entry, int, int)
}

func join(dir, name string) string {
	if dir == "/" {
		return dir + name
	}
	return dir + "/" + name
}

func within(path, dir string) bool {
	return dir != "" && (path == dir || strings.HasPrefix(path, dir+"/"))
}

func (s *scanner) blocked(path string) bool {
	p := strings.ToLower(path)
	p = strings.TrimPrefix(p, "/system/volumes/data/")
	return within("/"+strings.TrimPrefix(p, "/"), s.kiri)
}

// Reject non-local mount roots before attempting even a stat on them.
// During traversal, the kernel reports mount points on the underlying volume.
func checkRoot(path string) error {
	n, err := syscall.Getfsstat(nil, mntWait)
	if err != nil {
		return err
	}
	mounts := make([]syscall.Statfs_t, n+8)
	n, err = syscall.Getfsstat(mounts, mntWait)
	if err != nil {
		return err
	}
	for i := range min(n, len(mounts)) {
		m := &mounts[i]
		if m.Flags&localFS != 0 {
			continue
		}
		var name strings.Builder
		for _, v := range m.Mntonname {
			if v == 0 {
				break
			}
			name.WriteByte(byte(v))
		}
		if within(strings.ToLower(path), strings.ToLower(name.String())) {
			return syscall.EXDEV
		}
	}
	return nil
}

// Tree scans all descendants and keeps at most the 5,000 largest children of
// each visible directory. Hidden levels still contribute to every aggregate.
// Size counts allocated bytes once per inode within each subtree. Independent
// child sizes can overlap when the same inode has links in multiple children.
// Private counts the kernel's private allocation only if all links are inside
// the subtree. Unknown is allocation without a private-byte measurement.
func Tree(ctx context.Context, root string, levels int) (Entry, error) {
	return tree(ctx, root, levels, nil, nil)
}

// Stream is a one-level Tree with optional exclusions and immutable progress
// snapshots. Excluded directories are shown by name but never opened.
func Stream(ctx context.Context, root string, skip func(string) bool, emit func(Entry, int, int)) (Entry, error) {
	return tree(ctx, root, 1, skip, emit)
}

func tree(ctx context.Context, root string, levels int, skip func(string) bool, emit func(Entry, int, int)) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	if root == "" || levels < 0 {
		return Entry{}, syscall.EINVAL
	}
	s := &scanner{ctx: ctx, skip: skip, emit: emit,
		workers: make(chan struct{}, max(1, min(8, runtime.GOMAXPROCS(0)))-1)}
	base, err := s.metadata(root)
	if err != nil || !base.Dir {
		return base, err
	}
	s.root = base.Path
	a, err := s.walk(base, levels)
	if ctx.Err() != nil {
		return Entry{}, ctx.Err()
	}
	return a.Entry, err
}

// Metadata validates a local path without enumerating its children.
func Metadata(root string) (Entry, error) {
	return new(scanner).metadata(root)
}

func (s *scanner) metadata(root string) (Entry, error) {
	path, err := filepath.Abs(root)
	if err != nil {
		return Entry{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Entry{}, err
	}
	s.kiri = strings.ToLower(filepath.Join(home, "Kiri"))
	if s.blocked(path) {
		return Entry{}, syscall.EXDEV
	}
	if err := checkRoot(path); err != nil {
		return Entry{}, err
	}
	// Reject alternate paths through symlinks, including ancestor components.
	var st syscall.Stat_t
	for i := 1; i <= len(path); i++ {
		if i < len(path) && path[i] != '/' {
			continue
		}
		if err := syscall.Lstat(path[:i], &st); err != nil {
			return Entry{}, err
		}
		if st.Mode&syscall.S_IFMT == syscall.S_IFLNK || st.Flags&dataLess != 0 {
			return Entry{}, syscall.ELOOP
		}
	}
	base := Entry{Path: path, Name: filepath.Base(path), Modified: st.Mtimespec.Sec}
	switch st.Mode & syscall.S_IFMT {
	case syscall.S_IFREG:
		f := leaf(st.Blocks*512, privateSize(path), base.Modified, uint32(st.Nlink))
		f.Path, f.Name = base.Path, base.Name
		return f, nil
	case syscall.S_IFDIR:
		base.Dir = true
	default:
		return Entry{}, syscall.EINVAL
	}
	s.dev = st.Dev
	return base, nil
}

// Release the directory descriptor and batch buffer before descending.
// Each worker has at most one outstanding directory read at any time.
var buffers = sync.Pool{New: func() any { return new([128 << 10]byte) }}

func (s *scanner) list(a *aggregate, levels int) ([]Entry, error) {
	fd, err := syscall.Open(a.Path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|noFollow, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)
	var st syscall.Stat_t
	if err = syscall.Fstat(fd, &st); err != nil {
		return nil, err
	}
	if st.Dev != s.dev || st.Flags&dataLess != 0 {
		return nil, nil
	}
	a.Device, a.Inode = st.Dev, st.Ino
	buf := buffers.Get().(*[128 << 10]byte)
	defer buffers.Put(buf)
	var dirs []Entry
	extended := true
	for s.ctx.Err() == nil {
		n, err := readBulk(fd, buf[:], extended)
		if extended && (errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EINVAL)) {
			extended = false
			continue
		}
		if err != nil || n == 0 {
			return dirs, err
		}
		if err := s.batch(a, buf[:], n, levels, &dirs); err != nil {
			return dirs, err
		}
	}
	return nil, s.ctx.Err()
}

func (s *scanner) walk(base Entry, levels int) (aggregate, error) {
	a := aggregate{Entry: base}
	if s.skip != nil && base.Path != s.root && s.skip(base.Path) {
		return a, nil
	}
	dirs, err := s.list(&a, levels)
	if err != nil {
		a.Errors++
	}
	var report func(int)
	if s.emit != nil && base.Path == s.root {
		// Include pending directory names from the very first snapshot. Copy
		// only the displayed level, never the per-inode tracking map.
		finished := make([]bool, len(dirs))
		complete, total := a.directFiles, a.directFiles+len(dirs)
		var last time.Time
		report = func(index int) {
			if index >= 0 {
				finished[index] = true
				complete++
			}
			if complete != total && time.Since(last) < 250*time.Millisecond {
				return
			}
			last = time.Now()
			snap := a.Entry
			snap.Children = append([]Entry(nil), a.Children...)
			for i, d := range dirs {
				if len(snap.Children) >= maxChildren {
					break
				}
				if !finished[i] {
					snap.Children = append(snap.Children, d)
				}
			}
			sort.Sort(sort.Reverse(children(snap.Children)))
			s.emit(snap, total, complete)
		}
		report(-1)
	}
	if len(dirs) > 0 {
		var wg sync.WaitGroup
		var mu sync.Mutex
		visit := func(i int) {
			child, _ := s.walk(dirs[i], levels-1)
			mu.Lock()
			a.merge(child)
			if levels > 0 {
				a.keep(child.Entry)
			}
			if report != nil {
				report(i)
			}
			mu.Unlock()
		}
		for i := range dirs {
			if s.ctx.Err() != nil {
				break
			}
			if i+1 < len(dirs) {
				select {
				case s.workers <- struct{}{}:
					wg.Go(func() {
						defer func() { <-s.workers }()
						visit(i)
					})
					continue
				default:
				}
			}
			visit(i)
		}
		wg.Wait()
	}
	if len(a.Children) > 1 {
		sort.Sort(sort.Reverse(children(a.Children)))
	}
	return a, err
}

type children []Entry

func (v children) Len() int { return len(v) }
func (v children) Less(i, j int) bool {
	if v[i].Size == v[j].Size {
		return v[i].Name > v[j].Name
	}
	return v[i].Size < v[j].Size
}
func (v children) Swap(i, j int) { v[i], v[j] = v[j], v[i] }
func (v *children) Push(x any)   { *v = append(*v, x.(Entry)) }
func (v *children) Pop() any {
	last := len(*v) - 1
	e := (*v)[last]
	*v = (*v)[:last]
	return e
}

const maxChildren = 5000

func (a *aggregate) candidate(size int64) bool {
	return len(a.Children) < maxChildren || size >= a.Children[0].Size
}

func (a *aggregate) keep(e Entry) {
	h := (*children)(&a.Children)
	if len(a.Children) < maxChildren {
		a.Children = append(a.Children, e)
		if len(a.Children) == maxChildren {
			heap.Init(h)
		}
	} else if e.Size > a.Children[0].Size || (e.Size == a.Children[0].Size && e.Name < a.Children[0].Name) {
		a.Children[0] = e
		heap.Fix(h, 0)
	}
}
