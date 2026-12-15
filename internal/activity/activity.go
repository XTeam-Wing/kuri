// Package activity checks for local use of cleanup candidates. It neither
// opens the reported files nor exposes file lists or process information.
package activity

import (
	"bufio"
	"bytes"
	"context"
	"hash/maphash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type flags uint8

const (
	openFile flags = 1 << iota
	workingTree
	exactCWD
)

// Snapshot is immutable after Load. Complete means both inspections ran to
// completion. The caller should never infer inactivity from a failed probe.
type Snapshot struct {
	Complete bool
	home     string
	extra    []string
	seed     maphash.Seed
	paths    map[uint64]flags
	building bool
}

func newSnapshot(home string) *Snapshot {
	return &Snapshot{home: normalize(home), paths: make(map[uint64]flags), seed: maphash.MakeSeed()}
}

// Load uses the current user's local descriptor table and executable names.
// No process arguments, environment variables or user file contents are read.
func Load(ctx context.Context, home string) *Snapshot {
	return LoadWithRoots(ctx, home)
}

// LoadWithRoots also indexes descriptors under trusted temporary roots.
// Never accept a client-provided root or retain actual descriptor names.
func LoadWithRoots(ctx context.Context, home string, roots ...string) *Snapshot {
	s := newSnapshot(home)
	for _, root := range roots {
		if !filepath.IsAbs(root) || filepath.Clean(root) != root || root == "/" {
			return s
		}
		s.extra = append(s.extra, normalize(root))
	}
	if !filepath.IsAbs(home) || home == "/" || filepath.Clean(home) != home || ctx.Err() != nil {
		return s
	}
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	psOK := probe(ctx, s.executables, "/bin/ps", "-axo", "comm=")
	// -b avoids blocking path lookups on network mounts. Do not use -X:
	// on macOS it omits working directories and memory-mapped files.
	filesOK := probe(ctx, s.descriptors, "/usr/sbin/lsof",
		"-nP", "-b", "-w", "-l", "-u", strconv.Itoa(os.Getuid()), "-F0fn")
	s.Complete = psOK && filesOK && ctx.Err() == nil
	return s
}

func probe(ctx context.Context, read func(io.Reader) bool, executable string, args ...string) bool {
	if ctx.Err() != nil {
		return false
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Env = []string{"LC_ALL=en_US.UTF-8", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return false
	}
	limit := &io.LimitedReader{R: stdout, N: 64 << 20}
	ok := read(limit) && limit.N > 0
	if !ok {
		// The parser stopped before EOF. Do not leave the helper blocked on
		// a full pipe when output was malformed or exceeded the limit.
		_ = stdout.Close()
	}
	return cmd.Wait() == nil && ok
}

// Darwin occasionally reports the APFS data-volume alias. No canonicalization
// here may issue a filesystem lookup, especially through a mounted user path.
func normalize(path string) string {
	p := strings.ToLower(filepath.Clean(path))
	if strings.HasPrefix(p, "/system/volumes/data/") {
		p = strings.TrimPrefix(p, "/system/volumes/data")
	}
	if strings.HasPrefix(p, "/tmp/") || strings.HasPrefix(p, "/var/folders/") {
		p = "/private" + p
	}
	return p
}

func (s *Snapshot) boundary(path string) string {
	if strings.HasPrefix(path, s.home+"/") {
		return s.home
	}
	for _, root := range s.extra {
		if strings.HasPrefix(path, root+"/") {
			return root
		}
	}
	return ""
}

func (s *Snapshot) track(path string, cwd bool) {
	p := normalize(path)
	root := s.boundary(p)
	if root == "" {
		return
	}
	kind := openFile
	if cwd {
		kind = workingTree
	}
	for len(p) > len(root) {
		// Only salted hashes survive the scan.
		h := maphash.String(s.seed, p)
		seen := s.paths[h]
		s.paths[h] = seen | kind
		if cwd {
			s.paths[h] |= exactCWD
			cwd = false
		}
		if seen&kind != 0 {
			break
		}
		p = p[:strings.LastIndexByte(p, '/')]
	}
}

// NUL fields keep spaces, tabs and newlines in a filename unambiguous. lsof
// inserts an extra newline between process and descriptor records.
func field(data []byte, atEOF bool) (int, []byte, error) {
	if n := bytes.IndexByte(data, 0); n >= 0 {
		return n + 1, bytes.TrimPrefix(data[:n], []byte{'\n'}), nil
	}
	if atEOF && len(data) != 0 && !bytes.Equal(data, []byte{'\n'}) {
		return 0, nil, io.ErrUnexpectedEOF
	}
	return 0, nil, nil
}

func (s *Snapshot) descriptors(r io.Reader) bool {
	sc := bufio.NewScanner(r)
	sc.Split(field)
	var process, fd, cwd, sawCWD bool
	for sc.Scan() {
		b := sc.Bytes()
		if len(b) == 0 {
			return false
		}
		switch b[0] {
		case 'p':
			if _, err := strconv.ParseUint(string(b[1:]), 10, 32); err != nil || fd {
				return false
			}
			process, fd = true, false
		case 'f':
			if !process || fd || len(b) < 2 {
				return false
			}
			fd, cwd = true, string(b[1:]) == "cwd"
		case 'n':
			if !fd {
				return false
			}
			fd = false
			// An unnamed pipe or socket can have an empty 'n' field.
			if len(b) > 1 && b[1] == '/' {
				sawCWD = sawCWD || cwd
				s.track(string(b[1:]), cwd)
			}
		default:
			return false
		}
	}
	return !fd && sawCWD && sc.Err() == nil
}

func (s *Snapshot) executables(r io.Reader) bool {
	sc := bufio.NewScanner(r)
	found := false
	for sc.Scan() {
		name := strings.TrimSpace(sc.Text())
		if name == "" {
			continue
		}
		found = true
		switch filepath.Base(name) {
		case "go", "cgo", "compile":
			s.building = true
		case "asm", "link", "vet":
			if strings.Contains(name, "/pkg/tool/") {
				s.building = true
			}
		}
	}
	return found && sc.Err() == nil
}

// Reason returns a path-free explanation for excluding an item from bulk
// selection. A project cwd protects its own node_modules, never an arbitrary
// descendant repository's dependencies.
func (s *Snapshot) Reason(path string) string {
	if s == nil || !s.Complete {
		return "未能完整检查本机占用情况，已排除批量选择。"
	}
	p := normalize(path)
	if s.boundary(p) == "" {
		return ""
	}
	if s.building && p == s.home+"/library/caches/go-build" {
		return "Go 构建工具正在运行，请在构建结束后重新扫描。"
	}
	f := s.paths[maphash.String(s.seed, p)]
	if f&workingTree != 0 {
		return "有进程正在此目录或其子目录中工作，建议先退出相关程序。"
	}
	if f&openFile != 0 {
		return "有进程正在使用此目录中的文件，建议先退出相关程序。"
	}
	if parent, ok := strings.CutSuffix(p, "/node_modules"); ok && parent != s.home &&
		s.paths[maphash.String(s.seed, parent)]&exactCWD != 0 {
		return "有进程正在此项目中工作，建议先结束任务再处理依赖。"
	}
	return ""
}
