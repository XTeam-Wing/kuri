package advice

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"kuri/internal/contextinfo"
	"kuri/internal/scan"
)

// Keep project roots portable. Extra roots are relative to the current home
// and may not widen the scan to the whole home or traverse hidden folders.
func workspaces(home string) []string {
	roots := []string{"Developer", "Projects", "Code"}
	dir := filepath.Join(home, "Library", "Application Support", "Kuri")
	path := filepath.Join(dir, "workspaces.json")
	if !available(home, dir) || !ordinary(path) {
		return roots
	}
	f, err := os.Open(path)
	if err != nil {
		return roots
	}
	defer f.Close()
	const limit = 16 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	var extra []string
	if err != nil || len(data) > limit || json.Unmarshal(data, &extra) != nil || len(extra) > 32 {
		return roots
	}
next:
	for _, rel := range extra {
		if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.ContainsAny(rel, "\x00\r\n") {
			continue
		}
		for _, part := range strings.Split(rel, "/") {
			if skip(part) {
				continue next
			}
		}
		for _, existing := range roots {
			a, b := strings.ToLower(existing)+"/", strings.ToLower(rel)+"/"
			if strings.HasPrefix(a, b) || strings.HasPrefix(b, a) {
				continue next
			}
		}
		if available(home, filepath.Join(home, rel)) {
			roots = append(roots, rel)
		}
	}
	return roots
}

func bases(home string) []string {
	roots := []string{".codex/worktrees", ".codex-workspaces/worktrees", ".gemini/antigravity/worktrees", ".antigravity/worktrees"}
	for _, workspace := range workspaces(home) {
		base := filepath.Join(home, workspace)
		if !available(home, base) {
			continue
		}
		children, _ := os.ReadDir(base)
		for _, child := range children {
			if child.IsDir() && !skip(child.Name()) {
				roots = append(roots, filepath.Join(workspace, child.Name(), ".worktrees"))
			}
		}
		roots = append(roots, workspace)
	}
	return roots
}

func ordinary(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func skip(name string) bool {
	switch name {
	case "node_modules", "dist", "build", "target", "vendor", "Pods", "out", "coverage":
		return true
	}
	return strings.HasPrefix(name, ".")
}

// Check only repositories immediately under the allowed roots or one grouping
// folder below them. Never follow external paths printed by Git.
func projects(ctx context.Context, home string, send func(string, bool) bool) {
	var visit func(string, int) bool
	visit = func(dir string, depth int) bool {
		if ctx.Err() != nil {
			return false
		}
		if depth > 0 {
			meta, err := os.Lstat(filepath.Join(dir, ".git"))
			if err == nil {
				if meta.Mode().IsRegular() || meta.IsDir() {
					return send(dir, meta.Mode().IsRegular())
				}
				return true
			}
		}
		if depth == 2 {
			return true
		}
		files, _ := os.ReadDir(dir)
		for _, entry := range files {
			if entry.IsDir() && !skip(entry.Name()) && !visit(filepath.Join(dir, entry.Name()), depth+1) {
				return false
			}
		}
		return true
	}
	for _, base := range bases(home) {
		p := filepath.Join(home, base)
		if available(home, p) && !visit(p, 0) {
			return
		}
	}
}

func projectRoot(home, modules string) string {
	for _, base := range bases(home) {
		dir := filepath.Join(home, base)
		rel, err := filepath.Rel(dir, modules)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) < 2 || len(parts) > 5 {
			return ""
		}
		root := ""
		for i, part := range parts[:len(parts)-1] {
			if skip(part) {
				return ""
			}
			dir = filepath.Join(dir, part)
			meta, err := os.Lstat(filepath.Join(dir, ".git"))
			if err == nil {
				if root != "" || i >= 2 || len(parts)-i > 4 || (!meta.IsDir() && !meta.Mode().IsRegular()) {
					return ""
				}
				root = dir
			}
		}
		return root
	}
	return ""
}

// Use local metadata only. No network, optional index updates or fsmonitor.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	opts := []string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "core.untrackedCache=false"}
	if args[0] == "ls-files" {
		opts = append(opts, "--literal-pathspecs")
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append(opts, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/var/empty", "LANG=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1"}
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func rebuildable(ctx context.Context, root, modules string) bool {
	project := filepath.Dir(modules)
	if !ordinary(filepath.Join(project, "package.json")) {
		return false
	}
	if _, err := os.Lstat(filepath.Join(modules, ".git")); !os.IsNotExist(err) {
		return false
	}
	rel, err := filepath.Rel(root, modules)
	if err != nil || !filepath.IsLocal(rel) || strings.HasPrefix(rel, ":") {
		return false
	}
	// A workspace may keep its lock at the repository root. Require both
	// manifests in the index and on disk, even for a completely clean tree.
	tracked := false
	for dir := project; ; dir = filepath.Dir(dir) {
		for _, lock := range []string{"package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb", "npm-shrinkwrap.json"} {
			if !ordinary(filepath.Join(dir, lock)) {
				continue
			}
			name, _ := filepath.Rel(root, filepath.Join(dir, lock))
			manifest := filepath.Join(filepath.Dir(rel), "package.json")
			if _, err := git(ctx, root, "ls-files", "--error-unmatch", "--", manifest, name); err == nil {
				tracked = true
				break
			}
		}
		if tracked || dir == root {
			break
		}
	}
	if !tracked {
		return false
	}
	if _, err := git(ctx, root, "check-ignore", "-q", "--", rel); err != nil {
		return false
	}
	files, err := git(ctx, root, "ls-files", "-z", "--", rel)
	return err == nil && files == ""
}

func inspect(ctx context.Context, home, path string, linked bool, lookup *contextinfo.Index, emit func(Item)) {
	if !available(home, path) {
		return
	}
	var task contextinfo.Context
	var repoName string
	if linked {
		task = lookup.Lookup(ctx, path, "")
		if common, err := git(ctx, path, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil && strings.HasSuffix(common, "/.git") {
			repoName = filepath.Base(filepath.Dir(common))
		}
	}
	if repoName == "" {
		repoName = filepath.Base(path)
	}
	assign := func(item *Item) {
		item.Context = task
		item.Project = repoName
		item.Origin = owner(home, path)
	}
	modules := func(e scan.Entry) {
		if e.Errors > 0 || !available(home, e.Path) || projectRoot(home, e.Path) != path || !rebuildable(ctx, path, e.Path) {
			return
		}
		i := fromEntry(e, filepath.Base(filepath.Dir(e.Path))+" · node_modules", "deps", "package")
		if !linked && task.Source == "" {
			task = lookup.Lookup(ctx, path, "")
		}
		assign(&i)
		i.cache(true, "Git 已忽略此目录，清单和锁文件均已跟踪。恢复依赖需要重新安装。")
		i.Risk = "review"
		emit(i)
	}
	if linked {
		// Reuse nested totals. Never offer the containing worktree for trash.
		e, err := scan.Tree(ctx, path, 3)
		if err != nil || !e.Dir {
			return
		}
		var visit func(scan.Entry)
		visit = func(parent scan.Entry) {
			for _, child := range parent.Children {
				if !child.Dir {
					continue
				}
				if child.Name == "node_modules" {
					modules(child)
				} else if !skip(child.Name) {
					visit(child)
				}
			}
		}
		visit(e)
		i := fromEntry(e, filepath.Base(path), "worktree", "git")
		assign(&i)
		i.Parts = composition(e)
		assessTree(ctx, home, &i, e)
		// Persist only the count and allocation. A review re-discovers the
		// individual files and binds the selection to a short-lived ticket.
		for _, child := range e.Children {
			if child.Name != ".local" || !child.Dir || child.Size < 1_000_000 {
				continue
			}
			if candidates, err := Artifacts(ctx, home, i); err == nil {
				i.ArtifactCount = len(candidates)
				for _, file := range candidates {
					i.ArtifactBytes += file.Private
				}
			}
			break
		}
		emit(i)
		return
	}
	// Main checkouts are not review candidates. Look only for dependency
	// directories at the root, frontend/ or packages/<name>/ level.
	var find func(string, int)
	find = func(dir string, depth int) {
		if ctx.Err() != nil {
			return
		}
		if depth > 0 {
			if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
				return
			}
		}
		if ordinary(filepath.Join(dir, "package.json")) {
			p := filepath.Join(dir, "node_modules")
			if available(home, p) {
				if e, err := scan.Tree(ctx, p, 0); err == nil && e.Dir {
					modules(e)
				}
			}
		}
		if depth == 2 {
			return
		}
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if entry.IsDir() && !skip(entry.Name()) {
				find(filepath.Join(dir, entry.Name()), depth+1)
			}
		}
	}
	find(path, 0)
}

func assess(ctx context.Context, i *Item) {
	i.Risk = "keep"
	i.Score, i.Changed, i.Untracked = 0, 0, 0
	i.Reason = "无法完整核对 Git 状态，建议保留。"
	branch, err := git(ctx, i.Path, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return
	}
	if branch == "HEAD" {
		branch = "分离 HEAD"
	}
	i.Branch = branch
	if lock, err := git(ctx, i.Path, "rev-parse", "--path-format=absolute", "--git-path", "locked"); err == nil && ordinary(lock) {
		i.Reason = "Git 已锁定该工作树，建议保留。"
		return
	}
	// A repository-defined clean filter can execute external commands during
	// status. Skip the status probe entirely if local filters are configured.
	_, err = git(ctx, i.Path, "config", "--name-only", "--get-regexp", "^filter\\.")
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		return
	}
	dirty, err := git(ctx, i.Path, "status", "--porcelain=v1", "--ignore-submodules=none", "--untracked-files=normal")
	if err != nil {
		return
	}
	if dirty != "" {
		for _, entry := range strings.Split(dirty, "\n") {
			if strings.HasPrefix(entry, "??") {
				i.Untracked++
			} else {
				i.Changed++
			}
		}
		i.Reason = "含未提交的修改或未跟踪文件，建议保留。"
		return
	}
	base, _ := git(ctx, i.Path, "symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD")
	if base == "" {
		for _, candidate := range []string{"origin/main", "origin/master", "main", "master"} {
			if _, err := git(ctx, i.Path, "rev-parse", "--verify", "--quiet", candidate+"^{commit}"); err == nil {
				base = candidate
				break
			}
		}
	}
	if base == "" || base == branch {
		i.Reason = "无法确认独立的主分支，建议保留。"
		return
	}
	if _, err := git(ctx, i.Path, "merge-base", "--is-ancestor", "HEAD", base); err != nil {
		i.Reason = "当前提交未确认并入本地 " + base + "，建议保留。"
		return
	}
	days := age(i.Modified)
	if days < 7 {
		i.Reason = "近期有文件变更，可能正在使用。"
		return
	}
	i.Risk = "review"
	i.Score = rank(*i)
	i.Reason = fmt.Sprintf("工作区干净，提交已包含在本地 %s，%d 天未修改。", base, days)
}
