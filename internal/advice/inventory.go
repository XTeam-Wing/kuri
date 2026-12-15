package advice

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"kuri/internal/scan"
)

// WorkspaceEntry is explanatory only. A directory name or a Git registry
// entry never grants permission to move a checkout.
type WorkspaceEntry struct {
	Path, Project, Primary, Type, Source, Branch, Purpose, Head, ID string
	Modified, Private, Size                                         int64
	Linked, Registered, Main, Dirty                                 bool
}

type checkoutRef struct {
	branch, head string
	stale        bool
}

type registry struct {
	main   checkoutRef
	linked map[string]checkoutRef
}

func visibleProject(name string) bool {
	lower := strings.ToLower(name)
	if skip(lower) || !utf8.ValidString(name) || privateName.MatchString(name) ||
		strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return false
	}
	switch lower {
	case "bin", "obj", "deriveddata", "cache", "caches", "tmp", "temp", "venv", "__pycache__", "dependencies", "packages-cache", "keys", "ssh", "credentials", "certs":
		return false
	}
	return true
}

func localFolder(home, path string, mounts map[string]bool) bool {
	rel, err := filepath.Rel(home, path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." || filepath.Clean(path) != path {
		return false
	}
	dir := home
	for _, part := range strings.Split(rel, "/") {
		dir = filepath.Join(dir, part)
		if mounts[strings.ToLower(dir)] {
			return false
		}
	}
	meta, err := scan.Metadata(path)
	return err == nil && meta.Dir
}

// Parse only the small Git administrative pointers; no project file,
// remote URL, commit message or index is read. Linked worktrees created
// with --relative-paths resolve the targets relative to each pointer.
func gitPointer(path, prefix string) string {
	const noFollowAny = 0x20000000 // Darwin O_NOFOLLOW_ANY
	const limit = 4096
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Sys().(*syscall.Stat_t).Flags&excludedFlags != 0 {
		return ""
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NONBLOCK|noFollowAny, 0)
	if err != nil {
		return ""
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return ""
	}
	buf, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(buf) > limit {
		return ""
	}
	target, ok := strings.CutPrefix(strings.TrimSuffix(string(buf), "\n"), prefix)
	if !ok || target == "" || strings.ContainsAny(target, "\x00\n\r") {
		return ""
	}
	if !filepath.IsAbs(target) {
		return filepath.Join(filepath.Dir(path), target)
	}
	return filepath.Clean(target)
}

// The forward pointer must identify the exact administrative directory
// whose backlink names this checkout. A copy of another .git file fails.
func linkedPrimary(home, path string, mounts map[string]bool) string {
	marker := filepath.Join(path, ".git")
	admin := gitPointer(marker, "gitdir: ")
	common := filepath.Dir(filepath.Dir(admin))
	main := filepath.Dir(common)
	if filepath.Base(common) != ".git" || filepath.Dir(admin) != filepath.Join(common, "worktrees") ||
		main == path || !visibleProject(filepath.Base(main)) || !localFolder(home, admin, mounts) ||
		gitPointer(filepath.Join(admin, "gitdir"), "") != marker ||
		gitPointer(filepath.Join(admin, "commondir"), "") != common {
		return ""
	}
	return main
}

// Parse NUL records, including locked worktrees. A lock protects from
// removal but does not sever the relationship to the primary repository.
func readRegistry(ctx context.Context, main string) *registry {
	raw, err := git(ctx, main, "worktree", "list", "--porcelain", "-z")
	if err != nil || !strings.HasPrefix(raw, "worktree "+main+"\x00") {
		return nil
	}
	reg := &registry{linked: make(map[string]checkoutRef)}
	for index, record := range strings.Split(raw, "\x00\x00") {
		if record == "" {
			continue
		}
		parts := strings.Split(record, "\x00")
		name, ok := strings.CutPrefix(parts[0], "worktree ")
		if !ok || !filepath.IsAbs(name) || filepath.Clean(name) != name {
			return nil
		}
		var ref checkoutRef
		for _, field := range parts[1:] {
			switch {
			case strings.HasPrefix(field, "HEAD "):
				hash := strings.TrimPrefix(field, "HEAD ")
				if _, err := hex.DecodeString(hash); err != nil || len(hash) != 40 && len(hash) != 64 {
					return nil
				}
				ref.head = hash
			case strings.HasPrefix(field, "branch refs/heads/"):
				ref.branch = strings.TrimPrefix(field, "branch refs/heads/")
			case field == "detached":
				ref.branch = "分离 HEAD"
			case strings.HasPrefix(field, "prunable"):
				ref.stale = true
			}
		}
		if index == 0 {
			if ref.head == "" || ref.branch == "" || ref.stale {
				return nil
			}
			reg.main = ref
			continue
		}
		if _, dup := reg.linked[name]; dup || name == main || ref.head == "" || ref.branch == "" {
			ref.stale = true
		}
		reg.linked[name] = ref
	}
	return reg
}

func (r checkoutRef) short() string {
	if len(r.head) < 10 || strings.Trim(r.head, "0") == "" {
		return ""
	}
	return r.head[:10]
}

// Inventory enumerates only the first level of each configured workspace.
// Size, private bytes and dirty state are reused only for matching snapshots.
// No checkout is walked recursively and no status or remote query is run.
func Inventory(ctx context.Context, home string, items []Item) ([]WorkspaceEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validHome(home) {
		return nil, denied
	}
	mounts, err := artifactMounts(home)
	if err != nil {
		return nil, err
	}
	previous := map[string]Item{}
	for _, i := range items {
		if i.Group == "worktree" && i.ID == id(i.Path) {
			previous[i.Path] = i
		}
	}
	regs := map[string]*registry{}
	registryFor := func(main string) *registry {
		if _, seen := regs[main]; !seen {
			regs[main] = readRegistry(ctx, main)
		}
		return regs[main]
	}
	entries := []WorkspaceEntry{}
	for _, workspace := range workspaces(home) {
		dir := filepath.Join(home, workspace)
		if !localFolder(home, dir, mounts) {
			continue
		}
		children, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !child.IsDir() || !visibleProject(child.Name()) {
				continue
			}
			path := filepath.Join(dir, child.Name())
			if !localFolder(home, path, mounts) {
				continue
			}
			info, err := os.Lstat(path)
			if err != nil || !info.IsDir() || info.Sys().(*syscall.Stat_t).Flags&excludedFlags != 0 {
				continue
			}
			entry := WorkspaceEntry{Path: path, Modified: info.ModTime().Unix(), Type: "登记异常", Source: "无法核对 Git 登记，未归入任何项目"}
			marker := filepath.Join(path, ".git")
			if mounts[strings.ToLower(marker)] {
				continue
			}
			fi, err := os.Lstat(marker)
			switch {
			case os.IsNotExist(err):
				entry.Type, entry.Source = "普通目录", "顶层没有 .git，无法确定项目来源"
			case err != nil || fi.Sys().(*syscall.Stat_t).Flags&excludedFlags != 0:
			case fi.IsDir():
				r := registryFor(path)
				if r == nil {
					break
				}
				entry.Primary, entry.Project = path, child.Name()
				entry.Branch, entry.Head = r.main.branch, r.main.short()
				count := 0
				for _, ref := range r.linked {
					if !ref.stale {
						count++
					}
				}
				if count > 0 {
					entry.Main = true
					entry.Type, entry.Source = "主仓库", fmt.Sprintf("本地 Git 登记了 %d 棵工作树，主目录仅供查看", count)
				} else {
					entry.Type, entry.Source = "独立仓库", "拥有独立的 .git 目录，没有有效的关联工作树登记"
				}
			case fi.Mode().IsRegular():
				entry.Linked = true
				main := linkedPrimary(home, path, mounts)
				if main == "" {
					break
				}
				r := registryFor(main)
				if r == nil {
					break
				}
				ref, ok := r.linked[path]
				if !ok || ref.stale {
					break
				}
				entry.Registered = true
				entry.Type, entry.Primary, entry.Project = "关联工作树", main, filepath.Base(main)
				entry.Branch, entry.Head = ref.branch, ref.short()
				entry.Source = "Git 双向登记，提交与主仓库不同"
				if ref.head == r.main.head {
					entry.Source = "Git 双向登记，与主仓库处于同一提交"
				}
				if i, ok := previous[path]; ok && i.SameDirectory(info) && i.Branch == entry.Branch && i.Context.Commit == entry.Head {
					entry.ID, entry.Purpose = i.ID, i.Purpose
					if entry.Purpose == "" {
						entry.Purpose = i.Context.Purpose
					}
					entry.Dirty = i.Changed+i.Untracked > 0
					entry.Size, entry.Private, entry.Modified = i.Size, i.Private, i.Modified
				} else {
					entry.Source += "，未复用扫描结果"
				}
			}
			entries = append(entries, entry)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A deleted marker or two claimants are not a basis for attributing
	// a visible folder. Never trust a cached label or a matching prefix.
	claims := map[string]int{}
	names := map[string]int{}
	for main, reg := range regs {
		if reg == nil {
			continue
		}
		names[filepath.Base(main)]++
		for path := range reg.linked {
			claims[path]++
		}
	}
	for n := range entries {
		e := &entries[n]
		if claims[e.Path] > 0 && (!e.Registered || claims[e.Path] > 1) {
			*e = WorkspaceEntry{Path: e.Path, Modified: e.Modified, Type: "登记异常", Source: "Git 登记与实际目录不一致，未绑定项目"}
		} else if e.Primary != "" && names[e.Project] > 1 {
			e.Project, _ = filepath.Rel(home, e.Primary)
		}
	}
	return entries, nil
}
