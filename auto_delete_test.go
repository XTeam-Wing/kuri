//go:build darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"kuri/internal/advice"
)

// All deletion examples operate on synthetic fixtures below t.TempDir().
func TestAutoDeleteRejectSensitiveAndUnexpectedEntries(t *testing.T) {
	a, items := trashFixture(t)
	target := items[goCache]
	root := target.Path
	outside := filepath.Join(a.home, "protected")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	// Restore the original test directory after each injected child. The
	// preview must omit the entire candidate, not just the risky child.
	for _, name := range []string{"go.mod", "main.go", "index.tsx", "helper.py", "README", "readme.md", "Makefile", "HEAD", "package.json", "notes.txt", "photo.jpg", "unknown.payload", "result.ndjson", "secrets", "access-key.bin", "recovery.pem", "data.sqlite", "draft.pdf", "hidden\n.bin", ".git", ".env", ".ssh", "hardlink", "symlink", "pipe"} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(root, name)
			var err error
			switch name {
			case ".git", ".ssh", "secrets":
				err = os.Mkdir(p, 0700)
			case "hardlink":
				err = os.Link(outside, p)
			case "symlink":
				err = os.Symlink(outside, p)
			case "pipe":
				err = syscall.Mkfifo(p, 0600)
			default:
				err = os.WriteFile(p, []byte("keep"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer os.Remove(p)
			plan := autoPreviewFixture(t, a)
			for _, row := range plan.Items {
				if row.Path == root {
					t.Fatalf("accepted unsafe contents: %s", name)
				}
			}
			assertPayload(t, root, goCache)
			if data, err := os.ReadFile(outside); err != nil || string(data) != "keep" {
				t.Fatal("outside file changed")
			}
		})
	}
}

func TestAutoDeletePreflightBoundaries(t *testing.T) {
	a, items := trashFixture(t)
	item := items[goCache]
	s := autoSource{item: &item}
	for _, mount := range []string{a.home, item.Path, filepath.Join(item.Path, "nested")} {
		if _, err := inspectDelete(t.Context(), a.home, s, []string{strings.ToLower(mount)}, nil); err == nil {
			t.Fatalf("mount accepted: %s", mount)
		}
	}
	if !clearOfMounts(item.Path, []string{strings.ToLower(item.Path) + "-other"}) {
		t.Fatal("sibling mount rejected")
	}
	info, err := os.Lstat(filepath.Join(item.Path, "payload"))
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	for _, change := range []func(*syscall.Stat_t){
		func(s *syscall.Stat_t) { s.Uid++ }, func(s *syscall.Stat_t) { s.Nlink++ },
		func(s *syscall.Stat_t) { s.Flags |= 0x8000 }, func(s *syscall.Stat_t) { s.Flags |= 0x40000000 },
		func(s *syscall.Stat_t) { s.Dev++ },
	} {
		orig := *stat
		change(stat)
		if _, err := deleteMetadata(info, item.Device); err == nil {
			t.Fatal("untrusted identity accepted")
		}
		*stat = orig
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := inspectDelete(ctx, a.home, s, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled walk continued")
	}
	assertPayload(t, item.Path, goCache)
}

func TestAutoDeleteRechecksAfterPreview(t *testing.T) {
	for _, mode := range []string{"rewrite", "new child", "parent link", "replace parent", "link child"} {
		t.Run(mode, func(t *testing.T) {
			a, items := trashFixture(t)
			item := items[goCache]
			path := filepath.Join(item.Path, "payload")
			parent := filepath.Dir(item.Path)
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			p := autoPreviewFixture(t, a)
			q := request{Name: "permanent", Confirm: p.Ticket}
			for _, row := range p.Items {
				if row.ItemID == item.ID {
					q.IDs = []string{row.ID}
				}
			}
			if len(q.IDs) != 1 {
				t.Fatal("missing cache")
			}
			other := filepath.Join(a.home, "keep")
			if err = os.WriteFile(other, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			must := func(err error) {
				if err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "rewrite":
				// Same name, size and mtime; ctime must still invalidate it.
				time.Sleep(time.Millisecond)
				must(os.WriteFile(path, []byte(strings.Repeat("x", len(goCache))), 0600))
				must(os.Chtimes(path, before.ModTime(), before.ModTime()))
			case "new child":
				must(os.WriteFile(filepath.Join(item.Path, "other.bin"), []byte("new"), 0600))
			case "parent link":
				must(os.Rename(parent, parent+"-old"))
				must(os.Symlink(parent+"-old", parent))
			case "replace parent":
				must(os.Rename(parent, parent+"-old"))
				must(os.Mkdir(parent, 0700))
				must(os.Rename(filepath.Join(parent+"-old", "go-build"), item.Path))
			case "link child":
				must(os.Rename(path, path+"-old"))
				must(os.Symlink(other, path))
			}
			out, err := a.moveAuto(t.Context(), q)
			if err != nil || out.Moved != 0 || len(out.Failed) != 1 || len(a.history) > 0 {
				t.Fatalf("lost protected target %v %v", out, err)
			}
			if _, err = os.Lstat(path); err != nil {
				t.Fatal("changed entry deleted")
			}
			if data, err := os.ReadFile(other); err != nil || string(data) != "original" {
				t.Fatal("external file lost")
			}
		})
	}
}

func TestAutoDeleteNestedCacheAndProtectedSibling(t *testing.T) {
	a, items := trashFixture(t)
	target := items[goCache]
	bucket := filepath.Join(target.Path, "af", "nested")
	if err := os.MkdirAll(bucket, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bucket, strings.Repeat("af", 32)+"-d"), []byte("generated"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := advice.Discover(t.Context(), a.home, func(i advice.Item) {
		if i.ID == target.ID {
			a.items[i.ID] = annotate(i, time.Now())
		}
	}); err != nil {
		t.Fatal(err)
	}
	p := autoPreviewFixture(t, a)
	q := request{Name: "permanent", Confirm: p.Ticket}
	for _, row := range p.Items {
		if row.ItemID == target.ID {
			q.IDs = []string{row.ID}
		}
	}
	out, err := a.moveAuto(t.Context(), q)
	if err != nil || out.Moved != 1 || len(out.Failed) != 0 {
		t.Fatalf("nested cache %+v %v", out, err)
	}
	if _, err := os.Lstat(target.Path); !os.IsNotExist(err) {
		t.Fatal("nested cache not deleted")
	}
	assertPayload(t, items[npmCache].Path, npmCache)
}

func TestAutoDeleteRechecksAfterFinalWalk(t *testing.T) {
	for _, mode := range []string{"cancel", "write"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := trashFixture(t)
			p := autoPreviewFixture(t, a)
			s := a.autoPlan.sources[p.Items[0].ID]
			mounts, err := deleteMounts()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			expected := errDeleteChanged
			payload := filepath.Join(s.item.Path, "payload")
			want, err := os.ReadFile(payload)
			if err != nil {
				t.Fatal(err)
			}
			checked := false
			_, err = inspectDelete(ctx, a.home, s, mounts, func() error {
				checked = true
				if mode == "cancel" {
					expected = context.Canceled
					cancel()
					return ctx.Err()
				}
				// A read handle is allowed, but a write after the final walk is a change.
				want = []byte("changed after final walk")
				return os.WriteFile(payload, want, 0600)
			})
			if !checked || !errors.Is(err, expected) {
				t.Fatalf("final check ignored: %v", err)
			}
			got, err := os.ReadFile(payload)
			if err != nil || string(got) != string(want) {
				t.Fatal("changed payload lost")
			}
		})
	}
}

const generatedGoReadme = `This directory holds cached build artifacts from the Go build system.
Run "go clean -cache" if the directory is getting too large.
Run "go clean -fuzzcache" to delete the fuzz cache.
See go.dev to learn more about Go.
`

func TestAutoDeleteGoToolReadmeDigest(t *testing.T) {
	a, items := trashFixture(t)
	root := items[goCache].Path
	for _, bucket := range []string{"00", "7f", "ff"} {
		if err := os.Mkdir(filepath.Join(root, bucket), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("trim.txt", "1234567890")
	write("README", "personal notes")
	check := func(want bool) {
		plan := autoPreviewFixture(t, a)
		for _, row := range plan.Items {
			if row.Path == root {
				if !want {
					t.Fatal("unexpected README scope")
				}
				return
			}
		}
		if want {
			t.Fatal("tool metadata not recognized")
		}
	}
	check(false)
	write("README", strings.Repeat("x", 218))
	check(false)
	write("README", generatedGoReadme)
	check(true)
	// Even an exact copy reached through an alias cannot pass.
	original := filepath.Join(root, "README")
	alternate := filepath.Join(a.home, "README")
	if err := os.Rename(original, alternate); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(alternate, original); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(alternate, original); err != nil {
		t.Fatal(err)
	}
	check(true)
	write("00/README", strings.Repeat("x", 218))
	check(false)
}

// Feed the same catalog discovery, preview and permanent confirmation as
// normal operation, but only for disposable, synthetic directories.
func verifySyntheticCache(t *testing.T, a *app, path string) func(bool) {
	t.Helper()
	var found advice.Item
	if err := advice.Discover(t.Context(), a.home, func(i advice.Item) {
		if i.Path == path {
			found = annotate(i, time.Now())
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !autoCache(found) {
		t.Fatalf("fixture not recognized: %s", path)
	}
	a.items[found.ID] = found
	return func(want bool) {
		t.Helper()
		p := autoPreviewFixture(t, a)
		has := false
		for _, c := range p.Items {
			if c.Path == path {
				has = true
			}
		}
		if has != want {
			t.Fatalf("expected cache eligibility %v, got %v (%s)", want, has, path)
		}
	}
}

func TestAutoDeleteChromeBlocks(t *testing.T) {
	for _, rel := range []string{"Library/Application Support/Google/Chrome/GraphiteDawnCache", "Library/Application Support/Google/Chrome/Default/DawnWebGPUCache", npmCache} {
		t.Run(filepath.Base(rel), func(t *testing.T) {
			a, _ := trashFixture(t)
			root := filepath.Join(a.home, rel)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(os.MkdirAll(root, 0700))
			for _, name := range []string{"index", "data_0", "data_1", "data_2", "data_3", "f_00015d", "f_abc123"} {
				must(os.WriteFile(filepath.Join(root, name), []byte("example block"), 0600))
			}
			check := verifySyntheticCache(t, a, root)
			if rel == npmCache {
				check(false)
				return
			}
			check(true)
			marker := filepath.Join(root, "data_3")
			other := filepath.Join(a.home, "saved")
			must(os.Rename(marker, other))
			check(false)
			must(os.Symlink(other, marker))
			check(false)
			must(os.Remove(marker))
			must(os.Rename(other, marker))
			for _, name := range []string{"f_00015d.go", "f_0015d", "f_000015d", "f_BAC123", "data_4", "notes.bin", "README", "app.py", ".env"} {
				path := filepath.Join(root, name)
				must(os.WriteFile(path, []byte("keep"), 0600))
				check(false)
				must(os.Remove(path))
			}
			path := filepath.Join(root, "f_00099a")
			must(os.Mkdir(path, 0700))
			check(false)
			must(os.Remove(path))
			must(os.Link(marker, path))
			check(false)
			must(os.Remove(path))
			must(os.WriteFile(path, []byte("keep"), 0700))
			check(false)
			must(os.Remove(path))
			check(true)
		})
	}
}

func TestAutoDeleteGoShardsAndCompilerProgram(t *testing.T) {
	a, items := trashFixture(t)
	root := items[goCache].Path
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Remove(filepath.Join(root, "payload")))
	for i := range 256 {
		must(os.Mkdir(filepath.Join(root, fmt.Sprintf("%02x", i)), 0700))
	}
	write := func(name, content string, mode os.FileMode) {
		t.Helper()
		must(os.WriteFile(filepath.Join(root, name), []byte(content), mode))
	}
	write("README", generatedGoReadme, 0600)
	write("trim.txt", "1234567890", 0600)
	write("db/"+strings.Repeat("db", 32)+"-d", "synthetic", 0600)
	write("db/"+strings.Repeat("db", 32)+"-a", "record", 0600)
	program := "cd/" + strings.Repeat("cd", 32) + "-d"
	must(os.Mkdir(filepath.Join(root, program), 0700))
	write(program+"/demo", strings.Repeat("x", 1_000_001), 0755)
	check := verifySyntheticCache(t, a, root)
	check(true)
	for _, rel := range []string{
		"db/report.db", "db/payload", "db/cache.bin", "db/main.go", "db/" + strings.Repeat("bd", 32) + "-d",
		"ff/" + strings.Repeat("db", 32) + "-a", "db/" + strings.Repeat("db", 32) + "-z", "db/.git", "cd/report.bin", program + "/other",
	} {
		write(rel, "preserve", 0600)
		check(false)
		must(os.Remove(filepath.Join(root, rel)))
	}
	file := filepath.Join(root, program, "demo")
	must(os.Chmod(file, 0600))
	check(false)
	must(os.Chmod(file, 0755))
	for _, name := range []string{"main.py", "README", "private", "token", "foo.sh"} {
		dst := filepath.Join(root, program, name)
		must(os.Rename(file, dst))
		check(false)
		must(os.Rename(dst, file))
	}
	must(os.Remove(filepath.Join(root, "ff")))
	check(false)
	must(os.Mkdir(filepath.Join(root, "ff"), 0700))
	check(true)
	// A matching name in any other directory remains protected.
	must(os.Mkdir(filepath.Join(items[npmCache].Path, "db"), 0700))
	verifySyntheticCache(t, a, items[npmCache].Path)(false)
}

// Both automatic and explicitly forced deletions use this final, ordered
// walk. Changes to later entries must stop it and report partial deletion.
func TestAutoDeletePartialOnLateChange(t *testing.T) {
	a, items := trashFixture(t)
	item := items[goCache]
	later := filepath.Join(item.Path, "second.bin")
	if err := os.WriteFile(later, []byte("initial"), 0600); err != nil {
		t.Fatal(err)
	}
	s := autoSource{item: &item}
	mounts, err := deleteMounts()
	if err != nil {
		t.Fatal(err)
	}
	s.stamp, err = inspectDelete(t.Context(), a.home, s, mounts, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = inspectDelete(t.Context(), a.home, s, mounts, func() error {
		return os.WriteFile(later, []byte("modified during cleanup"), 0600)
	})
	if !errors.Is(err, errDeletePartial) {
		t.Fatalf("missing partial removal result: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(item.Path, "payload")); !os.IsNotExist(err) {
		t.Fatal("expected first file to be removed")
	}
	if got, err := os.ReadFile(later); err != nil || string(got) != "modified during cleanup" {
		t.Fatal("changed file lost")
	}
}
