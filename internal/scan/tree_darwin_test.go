//go:build darwin && cgo

package scan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAllocation(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	dir := filepath.Join(root, ".git", "objects")
	must(t, os.MkdirAll(dir, 0700))
	file := filepath.Join(dir, "仓库-01")
	must(t, os.WriteFile(file, []byte("fixture"), 0600))
	must(t, os.Truncate(file, 1<<30))
	must(t, os.Symlink(file, filepath.Join(root, "sym")))
	must(t, syscall.Mkfifo(filepath.Join(root, "fifo"), 0600))
	mod := time.Now().Add(time.Hour).Truncate(time.Second)
	must(t, os.Chtimes(file, mod, mod))
	var st syscall.Stat_t
	must(t, syscall.Lstat(file, &st))
	one, err := Tree(t.Context(), file, 0)
	must(t, err)
	if one.Size != st.Blocks*512 || one.Size >= 1<<30 || one.Files != 1 || one.Dir {
		t.Fatalf("unexpected single file %+v", one)
	}
	for level := range 4 {
		e, err := Tree(t.Context(), root, level)
		must(t, err)
		for depth := 0; depth <= level; depth++ {
			if e.Size != one.Size || e.Private != one.Private || e.Unknown != one.Unknown ||
				e.Modified != mod.Unix() || e.Files != 1 || e.Errors != 0 {
				t.Fatalf("level %d, depth %d, expected %+v got %+v", level, depth, one, e)
			}
			if depth == level {
				if len(e.Children) > 0 {
					t.Fatal("unexpected nested entries")
				}
			} else if len(e.Children) != 1 {
				t.Fatalf("expected one entry in %+v", e)
			} else {
				e = e.Children[0]
			}
		}
	}
	must(t, os.Link(file, filepath.Join(root, "link")))
	e, err := Tree(t.Context(), root, 2)
	must(t, err)
	if e.Files != 1 || e.Size != one.Size || len(e.Children) != 2 || e.Private != one.Private {
		t.Fatalf("hardlink counted incorrectly %+v", e)
	}
	for _, c := range e.Children {
		if c.Private != 0 {
			t.Fatalf("external link falsely private %+v", c)
		}
	}
}

func TestBlocked(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	t.Setenv("HOME", root)
	must(t, os.Mkdir(root+"/Kiri", 0700))
	must(t, os.WriteFile(root+"/Kiri/ignored", []byte("ignored"), 0600))
	must(t, os.Symlink(root+"/Kiri", root+"/symlink"))
	must(t, syscall.Mkfifo(root+"/fifo", 0600))
	for _, p := range []string{root + "/Kiri", root + "/Kiri/ignored", root + "/symlink", root + "/symlink/ignored", root + "/fifo"} {
		if _, err := Tree(t.Context(), p, 0); err == nil {
			t.Fatalf("%s not skipped", p)
		}
	}
	e, err := Tree(t.Context(), root, 1)
	must(t, err)
	if len(e.Children) != 0 || e.Files != 0 || e.Size != 0 {
		t.Fatalf("unexpected descendants %+v", e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Tree(ctx, root, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled scan: %v", err)
	}
}

func TestSharedBlocks(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	original := filepath.Join(root, "a")
	must(t, os.WriteFile(original, make([]byte, 64<<10), 0600))
	if err := exec.Command("/bin/cp", "-c", original, filepath.Join(root, "b")).Run(); err != nil {
		t.Skip("filesystem does not support clone copies")
	}
	e, err := Tree(t.Context(), root, 1)
	must(t, err)
	if e.Files != 2 || e.Size == 0 || e.Private != 0 || e.Unknown != 0 || e.Errors != 0 {
		t.Fatalf("expected separate inodes sharing blocks: %+v", e)
	}
}

func TestParallelLinks(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	original := filepath.Join(root, "original")
	must(t, os.WriteFile(original, []byte("fixture"), 0600))
	one, err := Tree(t.Context(), original, 0)
	must(t, err)
	for i := range 32 {
		dir := filepath.Join(root, fmt.Sprint(i))
		must(t, os.Mkdir(dir, 0700))
		must(t, os.Link(original, filepath.Join(dir, "alias")))
	}
	e, err := Tree(t.Context(), root, 2)
	must(t, err)
	if e.Size != one.Size || e.Private != one.Private || e.Files != 1 || len(e.Children) != 33 || e.Errors != 0 {
		t.Fatalf("inconsistent parent aggregate: %+v", e)
	}
	for _, c := range e.Children {
		if c.Size != one.Size || c.Private != 0 || c.Files != 1 {
			t.Fatalf("incorrect hard link attribution: %+v", c)
		}
	}
}

func TestChildLimit(t *testing.T) {
	var a aggregate
	for i := range maxChildren + 10 {
		a.keep(Entry{Size: int64(i), Name: fmt.Sprint(i)})
	}
	if len(a.Children) != maxChildren || a.Children[0].Size != 10 {
		t.Fatalf("unexpected child count %d or minimum size %d", len(a.Children), a.Children[0].Size)
	}
}

// Explicit opt-in: metadata only, no cache file contents.
func TestLocalCache(t *testing.T) {
	if os.Getenv("KURI_SCAN_LOCAL") != "1" {
		t.Skip("set KURI_SCAN_LOCAL=1 to measure local cache metadata")
	}
	home, err := os.UserHomeDir()
	must(t, err)
	for _, sub := range []string{"Library/Caches/go-build", "Library/pnpm/store"} {
		start := time.Now()
		got, err := Tree(t.Context(), filepath.Join(home, sub), 1)
		must(t, err)
		t.Logf("%s files=%d size=%d private=%d unknown=%d errors=%d children=%d elapsed=%v",
			sub, got.Files, got.Size, got.Private, got.Unknown, got.Errors, len(got.Children), time.Since(start))
		if got.Files == 0 || got.Size == 0 || got.Private+got.Unknown > got.Size {
			t.Error("unexpected cache measurements")
		}
	}
}
