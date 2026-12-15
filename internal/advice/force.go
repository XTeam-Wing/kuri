package advice

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

var forceDenied = errors.New("无法确认扫描目标的目录身份或 Git 登记，请重新扫描并核对")

// ForceTarget is for explicit, individually identified selections. The caller
// owns the content fingerprint and approval. Never infer a target from a path
// supplied by the UI, a recommendation, an age or a process snapshot.
// Only registered linked checkouts return a non-empty identity.
func ForceTarget(ctx context.Context, home string, item Item) (identity string, err error) {
	identity, _, err = forceTarget(ctx, home, item)
	return identity, err
}

func forceTarget(ctx context.Context, home string, item Item) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if !validHome(home) || item.ID != id(item.Path) || !available(home, item.Path) ||
		(item.Action != "reveal" && item.Action != "trash") {
		return "", "", forceDenied
	}
	mounts, err := artifactMounts(home)
	if err != nil || !localFolder(home, item.Path, mounts) || containsMount(mounts, item.Path) {
		return "", "", forceDenied
	}
	stat, err := os.Lstat(item.Path)
	if err != nil || !item.SameDirectory(stat) || stat.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return "", "", forceDenied
	}
	if item.Group == "worktree" && item.Icon == "git" {
		return forceCheckout(ctx, home, item, mounts)
	}
	// A non-checkout target must never become a repository between reviews.
	if _, err = os.Lstat(filepath.Join(item.Path, ".git")); !os.IsNotExist(err) {
		return "", "", forceDenied
	}
	switch item.Group {
	case "cache", "ai", "deps":
		for _, c := range catalog() {
			if c.group == item.Group && c.name == item.Name && c.icon == item.Icon && item.Path == filepath.Join(home, c.rel) {
				return "", "", nil
			}
		}
		if item.Group == "deps" && item.Icon == "package" && filepath.Base(item.Path) == "node_modules" &&
			item.Name == filepath.Base(filepath.Dir(item.Path))+" · node_modules" && Check(ctx, home, item) == nil {
			return "", "", nil
		}
	case "worktree":
		if item.Action == "reveal" && item.Icon == "codex" && item.Origin == "Codex" && item.Branch == "" &&
			item.Name == "Codex 目录 · "+filepath.Base(item.Path) && forceRemnant(home, item.Path) {
			return "", "", nil
		}
	}
	return "", "", forceDenied
}

func containsMount(mounts map[string]bool, root string) bool {
	prefix := strings.ToLower(root) + "/"
	for path := range mounts {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// Mirror remnants' direct-child scope. A newly attached checkout in a Codex
// grouping directory prevents treating the group as an ordinary leftover.
func forceRemnant(home, path string) bool {
	parent := filepath.Dir(path)
	if parent != filepath.Join(home, ".codex/worktrees") && parent != filepath.Join(home, ".codex-workspaces/worktrees") {
		return false
	}
	children, err := os.ReadDir(path)
	if err != nil {
		return false
	}
	for _, child := range children {
		if strings.EqualFold(child.Name(), ".git") {
			return false
		}
		if child.IsDir() {
			if _, err := os.Lstat(filepath.Join(path, child.Name(), ".git")); !os.IsNotExist(err) {
				return false
			}
		}
	}
	return true
}

// Unlike the recoverable move path, a force review can include a locked or
// dirty checkout, an unmerged branch or ignored files. It still requires an
// exact bidirectional registration. Never fall back to recursive deletion.
func forceCheckout(ctx context.Context, home string, item Item, mounts map[string]bool) (string, string, error) {
	path := item.Path
	if !treeCandidate(home, item) || item.Name != filepath.Base(path) || item.Origin != owner(home, path) {
		return "", "", forceDenied
	}
	marker := filepath.Join(path, ".git")
	admin := gitPointer(marker, "gitdir: ")
	common := filepath.Dir(filepath.Dir(admin))
	main := filepath.Dir(common)
	if filepath.Base(common) != ".git" || filepath.Dir(admin) != filepath.Join(common, "worktrees") ||
		!localFolder(home, admin, mounts) || containsMount(mounts, admin) ||
		strings.HasPrefix(strings.ToLower(main)+"/", strings.ToLower(path)+"/") ||
		strings.HasPrefix(strings.ToLower(path)+"/", strings.ToLower(common)+"/") ||
		gitPointer(filepath.Join(admin, "gitdir"), "") != marker ||
		gitPointer(filepath.Join(admin, "commondir"), "") != common ||
		item.Project != filepath.Base(main) {
		return "", "", forceDenied
	}
	// The identity binds both sides of the link and the full commit, including
	// the branch name when two branches currently share the same commit.
	h := sha256.New()
	for _, directory := range []string{path, main, common, admin} {
		info, err := os.Lstat(directory)
		if err != nil || !info.IsDir() {
			return "", "", forceDenied
		}
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid != uint32(os.Getuid()) || st.Dev != item.Device || directory == path && !item.SameDirectory(info) {
			return "", "", forceDenied
		}
		fmt.Fprintf(h, "%s\x00%d:%d\x00", directory, st.Dev, st.Ino)
	}
	for _, file := range []string{marker, filepath.Join(admin, "gitdir"), filepath.Join(admin, "commondir"), filepath.Join(admin, "HEAD")} {
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() {
			return "", "", forceDenied
		}
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid != uint32(os.Getuid()) || st.Nlink != 1 || st.Dev != item.Device {
			return "", "", forceDenied
		}
		hashMetadata(h, file, st)
	}
	registry := readRegistry(ctx, main)
	if registry == nil {
		return "", "", forceDenied
	}
	ref, ok := registry.linked[path]
	if !ok || ref.stale || ref.short() == "" || item.Context.Commit != "" && item.Context.Commit != ref.short() ||
		item.Branch != ref.branch {
		return "", "", forceDenied
	}
	for other := range registry.linked {
		if other != path && strings.HasPrefix(strings.ToLower(other)+"/", strings.ToLower(path)+"/") {
			return "", "", forceDenied
		}
	}
	info, err := git(ctx, path, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--git-dir", "HEAD")
	if err != nil || info != strings.Join([]string{path, common, admin, ref.head}, "\n") {
		return "", "", forceDenied
	}
	fmt.Fprintf(h, "%s\x00%s", ref.branch, ref.head)
	return fmt.Sprintf("%x", h.Sum(nil)), main, ctx.Err()
}

// RemoveForcedTree leaves all branches and the primary checkout intact.
// Use the verified primary as Git's work directory and the full linked path.
// The read-only git helper's four-second timeout would interrupt a large
// removal mid-operation. Once confirmed, let Git finish its registry update.
func RemoveForcedTree(ctx context.Context, home string, item Item, identity string) error {
	if identity == "" || item.Group != "worktree" || item.Icon != "git" {
		return forceDenied
	}
	current, main, err := forceTarget(ctx, home, item)
	if err != nil {
		return err
	}
	if main == "" || current != identity {
		return treeChanged
	}
	cmd := exec.Command("/usr/bin/git", "--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "core.untrackedCache=false",
		"worktree", "remove", "--force", "--force", "--", item.Path)
	cmd.Dir = main
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/var/empty", "LANG=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1"}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cmd.Run(); err != nil {
		return errors.New("Git 未能完整移除该附加工作树，可能已有部分内容被删除，请重新扫描")
	}
	if _, err := os.Lstat(item.Path); !os.IsNotExist(err) {
		return errors.New("无法确认附加工作树已移除，请重新扫描")
	}
	return nil
}
