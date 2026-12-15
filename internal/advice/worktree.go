package advice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"kuri/internal/scan"
)

// TreeReview never grants permission to the general cache-cleaning endpoint.
type TreeReview struct {
	Head    string   `json:"head"`
	Ignored []string `json:"ignored"`
	Count   int      `json:"count"`
	Movable bool     `json:"movable"`
}

var (
	trashTreeName = regexp.MustCompile(`^Kuri-[a-fA-F0-9]+$`)
	invalidTree   = errors.New("无法确认独立工作树的登记、路径或锁定状态，请保留原目录")
	treeChanged   = errors.New("工作树有变化，请重新扫描后复核")
)

func knownTree(home, path string) bool {
	if filepath.Clean(path) != path || !available(home, filepath.Dir(path)) {
		return false
	}
	for _, root := range bases(home) {
		base := filepath.Join(home, root)
		rel, err := filepath.Rel(base, path)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		parts := strings.Split(rel, "/")
		if len(parts) > 2 {
			return false
		}
		for _, name := range parts {
			if skip(name) || strings.ContainsAny(name, "\r\n") {
				return false
			}
		}
		_, err = os.Lstat(filepath.Join(filepath.Dir(path), ".git"))
		return os.IsNotExist(err)
	}
	return false
}

func trashTree(home, path string) bool {
	parent := filepath.Join(home, ".Trash")
	return filepath.Clean(path) == path && filepath.Dir(path) == parent &&
		trashTreeName.MatchString(filepath.Base(path)) && available(home, parent)
}

// Check both directions of the link: the worktree's .git pointer and the
// main checkout's registry must independently identify this exact directory.
func registered(ctx context.Context, home, path string) (main, head string, err error) {
	if !available(home, path) || !ordinary(filepath.Join(path, ".git")) {
		return "", "", invalidTree
	}
	info, err := git(ctx, path, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--git-dir", "HEAD")
	parts := strings.Split(info, "\n")
	if err != nil || len(parts) != 4 || parts[0] != path {
		return "", "", invalidTree
	}
	common, admin, head := parts[1], parts[2], parts[3]
	main = filepath.Dir(common)
	if filepath.Base(common) != ".git" || filepath.Dir(admin) != filepath.Join(common, "worktrees") ||
		!available(home, admin) || strings.HasPrefix(main, path+"/") || main == path ||
		!ordinary(filepath.Join(admin, "gitdir")) || !ordinary(filepath.Join(admin, "HEAD")) ||
		!ordinary(filepath.Join(admin, "commondir")) || !ordinary(filepath.Join(admin, "index")) {
		return "", "", invalidTree
	}
	for _, name := range []string{"locked", "index.lock", "HEAD.lock", "MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_START", "sequencer", "modules"} {
		if _, err := os.Lstat(filepath.Join(admin, name)); !os.IsNotExist(err) {
			return "", "", invalidTree
		}
	}
	if _, err := os.Lstat(filepath.Join(path, ".gitmodules")); !os.IsNotExist(err) {
		return "", "", invalidTree
	}
	trees, err := git(ctx, main, "worktree", "list", "--porcelain", "-z")
	if err != nil || !strings.HasPrefix(trees, "worktree "+main+"\x00") {
		return "", "", invalidTree
	}
	found := false
	for _, row := range strings.Split(trees, "\x00\x00") {
		fields := strings.Split(row, "\x00")
		if fields[0] == "worktree "+path {
			if found || len(fields) != 3 || fields[1] != "HEAD "+head || !(fields[2] == "detached" || strings.HasPrefix(fields[2], "branch refs/heads/")) {
				return "", "", invalidTree
			}
			found = true
		}
		if strings.HasPrefix(fields[0], "worktree "+path+"/") {
			return "", "", invalidTree
		}
	}
	if !found {
		return "", "", invalidTree
	}
	// Even a clean status can hide gitlinks, skip-worktree or assume-unchanged
	// entries. Do not move sparse checkouts or repositories with submodules.
	index, err := git(ctx, path, "ls-files", "-v", "--stage", "-z")
	if err != nil {
		return "", "", invalidTree
	}
	for _, row := range strings.Split(index, "\x00") {
		if row != "" && (!strings.HasPrefix(row, "H ") || strings.HasPrefix(row, "H 160000 ")) {
			return "", "", invalidTree
		}
	}
	return main, head, nil
}

func inspectTree(ctx context.Context, home string, item Item) (TreeReview, string, error) {
	var out TreeReview
	if err := ctx.Err(); err != nil {
		return out, "", err
	}
	if !validHome(home) || item.Group != "worktree" || item.Action != "reveal" || item.ID != id(item.Path) || !knownTree(home, item.Path) {
		return out, "", invalidTree
	}
	main, head, err := registered(ctx, home, item.Path)
	if err != nil {
		return out, "", err
	}
	detail, err := scan.Tree(ctx, item.Path, 0)
	if err != nil || detail.Errors != 0 || !detail.Dir || detail.Size != item.Size || detail.Modified != item.Modified {
		return out, "", treeChanged
	}
	if age(detail.Modified) < 7 {
		return out, "", errors.New("工作树最近七天内有变动，请保留")
	}
	branch := item.Branch
	assess(ctx, &item)
	if item.Risk != "review" {
		return out, "", errors.New(item.Reason)
	}
	if item.Branch != branch {
		return out, "", treeChanged
	}
	// Use NUL records to keep spaces and punctuation in filenames intact.
	ignored, err := git(ctx, item.Path, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-t", "-z")
	if err != nil {
		return out, "", invalidTree
	}
	out = TreeReview{Head: head, Ignored: []string{}}
	for _, row := range strings.Split(ignored, "\x00") {
		if row == "" {
			continue
		}
		// The -t status prefix preserves leading spaces even though the common
		// Git wrapper trims command-level whitespace.
		_, name, tagged := strings.Cut(row, " ")
		if !tagged || !utf8.ValidString(name) || strings.ContainsAny(name, "\r\n") || !filepath.IsLocal(name) {
			return TreeReview{}, "", invalidTree
		}
		out.Count++
		if out.Count <= 20 {
			out.Ignored = append(out.Ignored, name)
		}
	}
	return out, main, nil
}

// InspectTree samples ignored paths without reading their contents. A preview
// alone does not imply that all ignored material is safe to move.
func InspectTree(ctx context.Context, home string, item Item) (TreeReview, error) {
	out, _, err := inspectTree(ctx, home, item)
	if err != nil {
		return TreeReview{}, err
	}
	out.Movable = reviewedIgnores(ctx, home, item.Path, out)
	return out, ctx.Err()
}

func reviewedIgnores(ctx context.Context, home, path string, review TreeReview) bool {
	if review.Count != len(review.Ignored) {
		return false
	}
	for _, name := range review.Ignored {
		p := filepath.Join(path, name)
		switch {
		case filepath.Base(p) == ".DS_Store":
			if !available(home, filepath.Dir(p)) || !ordinary(p) {
				return false
			}
		case filepath.Base(p) == "node_modules" && strings.HasSuffix(name, "/"):
			if !available(home, p) || projectRoot(home, p) != path || !rebuildable(ctx, path, p) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func relocate(ctx context.Context, home, main, src, dest string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !available(home, src) || !available(home, filepath.Dir(dest)) || !available(home, main) {
		return invalidTree
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		return errors.New("目标位置已存在或不可访问，不会覆盖")
	}
	var a, b syscall.Stat_t
	if syscall.Lstat(src, &a) != nil || syscall.Lstat(filepath.Dir(dest), &b) != nil || a.Dev != b.Dev {
		return errors.New("仅支持同一文件系统内的工作树移动")
	}
	// Do not interrupt a move halfway through a registry update on client
	// disconnect. Git owns the move, including registration and branch state.
	if _, err := git(context.WithoutCancel(ctx), main, "worktree", "move", "--", src, dest); err != nil {
		return errors.New("Git 未能移动工作树，请检查登记和目录状态")
	}
	return nil
}

// MoveTree is deliberately separate from Check and ordinary cache trash.
func MoveTree(ctx context.Context, home string, item Item, review TreeReview, dest string, finalCheck ...func() error) error {
	if !validHome(home) || !trashTree(home, dest) {
		return invalidTree
	}
	now, main, err := inspectTree(ctx, home, item)
	if err != nil {
		return err
	}
	if now.Head != review.Head || now.Count != review.Count || !slices.Equal(now.Ignored, review.Ignored) {
		return treeChanged
	}
	if !review.Movable || !reviewedIgnores(ctx, home, item.Path, now) {
		return errors.New("存在未能确认可重建的忽略项，或超过二十项，请在访达中人工检查")
	}
	for _, check := range finalCheck {
		if err := check(); err != nil {
			return err
		}
	}
	return relocate(ctx, home, main, item.Path, dest)
}

// RestoreTree keeps any later changes in the moved checkout. Never reset,
// overwrite an existing location, force movement or delete a branch.
func RestoreTree(ctx context.Context, home, src, dest string) error {
	if !validHome(home) || !trashTree(home, src) || !knownTree(home, dest) {
		return invalidTree
	}
	main, _, err := registered(ctx, home, src)
	if err != nil {
		return err
	}
	return relocate(ctx, home, main, src, dest)
}
