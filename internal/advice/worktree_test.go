package advice

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

type treeFixture struct{ home, main, tree, trash string }

func newTreeFixture(t *testing.T) treeFixture {
	t.Helper()
	home := testHome(t)
	f := treeFixture{home, filepath.Join(home, "Code/source"), filepath.Join(home, ".codex/worktrees/fixture/source"), filepath.Join(home, ".Trash/Kuri-abc009")}
	if err := os.Mkdir(filepath.Dir(f.trash), 0700); err != nil {
		t.Fatal(err)
	}
	file(t, filepath.Join(f.main, ".gitignore"), "node_modules/\n.DS_Store\nprivate/\n*.tmp\n")
	file(t, filepath.Join(f.main, "package.json"), "{}")
	file(t, filepath.Join(f.main, "package-lock.json"), "{}")
	gitFixture(t, f.main, "init", "-q", "-b", "main")
	gitFixture(t, f.main, "add", ".")
	gitFixture(t, f.main, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "Fixture")
	gitFixture(t, f.main, "worktree", "add", "-q", "-b", "completed", f.tree)
	return f
}

func (f treeFixture) aged(t *testing.T) Item {
	t.Helper()
	old := time.Now().Add(-14 * 24 * time.Hour)
	err := filepath.WalkDir(f.tree, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		return os.Chtimes(path, old, old)
	})
	if err != nil {
		t.Fatal(err)
	}
	item := discover(t, f.home)[f.tree]
	if item.Action != "reveal" || item.ID == "" {
		t.Fatalf("unexpected item %+v", item)
	}
	return item
}

func TestTreeMoveRestore(t *testing.T) {
	f := newTreeFixture(t)
	file(t, filepath.Join(f.tree, "node_modules/pkg/example.js"), "example")
	item := f.aged(t)
	review, err := InspectTree(t.Context(), f.home, item)
	if err != nil || !review.Movable || review.Head == "" || review.Count != 1 || !slices.Equal(review.Ignored, []string{"node_modules/"}) {
		t.Fatalf("review %+v %v", review, err)
	}
	if err := MoveTree(t.Context(), f.home, item, review, f.trash); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(f.tree); !os.IsNotExist(err) {
		t.Fatal("original location still present")
	}
	if branch, err := git(t.Context(), f.trash, "branch", "--show-current"); err != nil || branch != "completed" {
		t.Fatalf("branch %s: %v", branch, err)
	}
	if err := RestoreTree(t.Context(), f.home, f.trash, filepath.Join(f.home, "other")); err == nil {
		t.Fatal("restored outside roots")
	}
	if err := os.Mkdir(f.tree, 0700); err != nil {
		t.Fatal(err)
	}
	if err := RestoreTree(t.Context(), f.home, f.trash, f.tree); err == nil {
		t.Fatal("overwrote existing target")
	}
	if err := os.Rename(f.tree, f.tree+".other"); err != nil {
		t.Fatal(err)
	}
	if err := RestoreTree(t.Context(), f.home, f.trash, f.tree); err != nil {
		t.Fatal(err)
	}
	if !ordinary(filepath.Join(f.tree, "node_modules/pkg/example.js")) {
		t.Fatal("missing dependency")
	}
	if _, head, err := registered(t.Context(), f.home, f.tree); err != nil || head != review.Head {
		t.Fatalf("restored %s %v", head, err)
	}
}

func TestTreeMoveGuards(t *testing.T) {
	f := newTreeFixture(t)
	item := f.aged(t)
	review, err := InspectTree(t.Context(), f.home, item)
	if err != nil {
		t.Fatal(err)
	}
	for _, dst := range []string{f.tree, f.trash + "xx", f.trash + "/../Kuri-12", filepath.Join(f.home, "Kuri-1234")} {
		if MoveTree(t.Context(), f.home, item, review, dst) == nil {
			t.Fatalf("invalid destination %s", dst)
		}
	}
	for _, bad := range []TreeReview{{Head: "other"}, {Head: review.Head, Count: 1, Ignored: []string{"x"}}} {
		if MoveTree(t.Context(), f.home, item, bad, f.trash) == nil {
			t.Fatal("stale review accepted")
		}
	}
	if err := os.Mkdir(f.trash, 0700); err != nil {
		t.Fatal(err)
	}
	if MoveTree(t.Context(), f.home, item, review, f.trash) == nil {
		t.Fatal("replaced existing path")
	}
	trash := filepath.Dir(f.trash)
	if err := os.Rename(trash, trash+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(trash+"-old", trash); err != nil {
		t.Fatal(err)
	}
	if MoveTree(t.Context(), f.home, item, review, f.trash+"abcd") == nil {
		t.Fatal("symlink accepted")
	}
}

func TestInspectRejectsUnsafeTree(t *testing.T) {
	for _, name := range []string{"main", "locked", "dirty", "unmerged", "recent", "submodule", "hidden changes"} {
		t.Run(name, func(t *testing.T) {
			f := newTreeFixture(t)
			switch name {
			case "locked":
				gitFixture(t, f.main, "worktree", "lock", f.tree)
			case "dirty":
				file(t, filepath.Join(f.tree, "changed.txt"), "new")
			case "unmerged":
				gitFixture(t, f.tree, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "Unmerged")
			case "submodule":
				file(t, filepath.Join(f.tree, ".gitmodules"), "")
			case "hidden changes":
				gitFixture(t, f.tree, "update-index", "--assume-unchanged", "package.json")
			}
			item := f.aged(t)
			if name == "main" {
				item.Path = f.main
				item.ID = id(f.main)
			}
			if name == "recent" {
				now := time.Now()
				if err := os.Chtimes(f.tree, now, now); err != nil {
					t.Fatal(err)
				}
				item.Modified = now.Unix()
			}
			if _, err := InspectTree(t.Context(), f.home, item); err == nil {
				t.Fatal("unsafe tree accepted")
			}
		})
	}
}

func TestIgnoredPreviewCannotAuthorizeUnknownMaterial(t *testing.T) {
	f := newTreeFixture(t)
	file(t, filepath.Join(f.tree, "private/local.go"), "package local")
	for _, count := range []int{1, 23} {
		for n := 1; n < count; n++ {
			file(t, filepath.Join(f.tree, fmt.Sprintf("local-%d.tmp", n)), "example")
		}
		item := f.aged(t)
		report, err := InspectTree(t.Context(), f.home, item)
		if err != nil || report.Movable || report.Count != count || len(report.Ignored) != min(count, 20) {
			t.Fatalf("review %+v %v", report, err)
		}
		report.Movable = true // A forged UI flag must not authorize local files.
		if MoveTree(t.Context(), f.home, item, report, f.trash) == nil {
			t.Fatal("moved unknown ignored files")
		}
	}
}
