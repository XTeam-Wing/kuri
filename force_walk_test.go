//go:build darwin

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"kuri/internal/advice"
)

func forceWalkFixture(t *testing.T) (string, advice.Item) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "Code", "fixture")
	if err := os.MkdirAll(filepath.Join(dir, ".hidden"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden", "HEAD"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	stat := fi.Sys().(*syscall.Stat_t)
	return home, advice.Item{Path: dir, Device: stat.Dev, Inode: stat.Ino}
}

func TestForceWalkUnlinksOnlyReviewedNames(t *testing.T) {
	home, item := forceWalkFixture(t)
	file := filepath.Join(home, "retained.txt")
	if err := os.WriteFile(file, []byte("other data"), 0600); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Link(file, filepath.Join(item.Path, "first")))
	must(os.Link(file, filepath.Join(item.Path, ".hidden", "second")))
	must(os.Link(filepath.Join(item.Path, "main.go"), filepath.Join(item.Path, "third")))
	must(os.Symlink(home, filepath.Join(item.Path, "outside")))
	must(os.Symlink(file, filepath.Join(item.Path, "alias")))
	must(os.Symlink("missing", filepath.Join(item.Path, "dangling")))
	must(os.Symlink("missing", filepath.Join(item.Path, ".git")))
	must(os.Symlink(".", filepath.Join(item.Path, "loop")))
	before, err := forceWalk(t.Context(), home, item, nil)
	must(err)
	if _, err := os.Stat(filepath.Join(item.Path, "main.go")); err != nil {
		t.Fatal("preview changed contents")
	}
	after, err := forceWalk(t.Context(), home, item, &before)
	must(err)
	if before != after || before == [32]byte{} {
		t.Fatal("unexpected fingerprint")
	}
	if _, err = os.Lstat(item.Path); !os.IsNotExist(err) {
		t.Fatal("directory not removed")
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "other data" {
		t.Fatal("external link target changed")
	}
}

func TestForceWalkRejectsReplacements(t *testing.T) {
	for _, mode := range []string{"metadata", "new file", "link target", "hard link", "replaced", "cancel", "wrong stamp"} {
		t.Run(mode, func(t *testing.T) {
			home, item := forceWalkFixture(t)
			link := filepath.Join(item.Path, "alias")
			file := filepath.Join(item.Path, "main.go")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(os.Symlink("main.go", link))
			stamp, err := forceWalk(t.Context(), home, item, nil)
			must(err)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch mode {
			case "metadata":
				must(os.Chmod(file, 0400))
			case "new file":
				must(os.WriteFile(filepath.Join(item.Path, "note"), []byte("new"), 0600))
			case "link target":
				must(os.Remove(link))
				must(os.Symlink(home, link))
			case "hard link":
				must(os.Link(file, filepath.Join(home, "copy")))
			case "replaced":
				must(os.Rename(item.Path, item.Path+".old"))
				must(os.Mkdir(item.Path, 0700))
			case "cancel":
				cancel()
			case "wrong stamp":
				stamp[0] ^= 1
			}
			_, err = forceWalk(ctx, home, item, &stamp)
			if err == nil || errors.Is(err, errDeletePartial) {
				t.Fatalf("unexpected deletion: %v", err)
			}
			if _, err = os.Stat(item.Path); err != nil {
				t.Fatal("removed unconfirmed contents")
			}
		})
	}
}

func TestForceWalkBoundary(t *testing.T) {
	home, item := forceWalkFixture(t)
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(filepath.Dir(item.Path), alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "/", home, filepath.Dir(home), filepath.Base(item.Path), home + "/Code/../Code/fixture", filepath.Join(alias, "fixture"), filepath.Join(item.Path, "main.go")} {
		i := item
		i.Path = path
		if _, err := forceWalk(t.Context(), home, i, nil); err == nil {
			t.Fatalf("untrusted path %q accepted", path)
		}
	}
	if _, err := forceWalk(t.Context(), "/", item, nil); err == nil {
		t.Fatal("root home accepted")
	}
	other := item
	other.Device++
	if _, err := forceWalk(t.Context(), home, other, nil); err == nil {
		t.Fatal("cross-device target accepted")
	}
	if err := syscall.Mkfifo(filepath.Join(item.Path, "socket-fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := forceWalk(t.Context(), home, item, nil); err == nil {
		t.Fatal("special file accepted")
	}
}

func TestForceWalkGitMarkers(t *testing.T) {
	home, item := forceWalkFixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(item.Path, ".git")
	must(os.WriteFile(marker, []byte("gitdir: test"), 0600))
	if _, err := forceWalk(t.Context(), home, item, nil); err == nil {
		t.Fatal("unregistered git accepted")
	}
	item.Group = "worktree"
	item.Icon = "git"
	stamp, err := forceWalk(t.Context(), home, item, nil)
	must(err)
	if _, err := forceWalk(t.Context(), home, item, &stamp); err == nil {
		t.Fatal("checkout must use git removal")
	}
	nested := filepath.Join(item.Path, ".hidden", ".GiT")
	must(os.WriteFile(nested, []byte("gitdir: nested"), 0600))
	if _, err = forceWalk(t.Context(), home, item, nil); err == nil {
		t.Fatal("nested pointer accepted")
	}
	must(os.Remove(nested))
	must(os.Mkdir(nested, 0700))
	if _, err = forceWalk(t.Context(), home, item, nil); err == nil {
		t.Fatal("nested repository accepted")
	}
	must(os.Remove(nested))
	must(os.Remove(marker))
	must(os.Mkdir(marker, 0700))
	if _, err = forceWalk(t.Context(), home, item, nil); err == nil {
		t.Fatal("main repository accepted")
	}
}
