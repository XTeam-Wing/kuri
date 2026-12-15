package advice

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestManualCatalog(t *testing.T) {
	home := testHome(t)
	t.Setenv("HOME", home)
	for _, c := range catalog() {
		file(t, filepath.Join(home, c.rel, "fixture"), "sample")
	}
	items := discover(t, home)
	for _, c := range catalog() {
		i := items[filepath.Join(home, c.rel)]
		want := !c.rebuild && (c.group == "cache" || c.group == "ai" || c.group == "deps")
		if i.ID == "" || ManualAllowed(i) != want || ManualAllowedAt(home, i) != want {
			t.Fatalf("unexpected allowlist decision for %s", c.rel)
		}
		if want && Check(t.Context(), home, i) == nil {
			t.Fatalf("manual directory accepted for ordinary trash: %s", c.rel)
		}
	}
}

func TestManualForgery(t *testing.T) {
	home := testHome(t)
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".cache/modelscope/models")
	file(t, filepath.Join(path, "payload"), "sample")
	item := discover(t, home)[path]
	for _, mutate := range []func(*Item){
		func(i *Item) { i.ID = "not-issued" },
		func(i *Item) { i.Name = "wrong display" },
		func(i *Item) { i.Group = "worktree" },
		func(i *Item) { i.Group = "docker" },
		func(i *Item) { i.Group = "deps" },
		func(i *Item) { i.Profile = "safe" },
		func(i *Item) { i.Risk = "review" },
		func(i *Item) { i.Active = "正在使用" },
		func(i *Item) { i.Inode = 0 },
		func(i *Item) { i.Action = "trash" },
		func(i *Item) { i.Path = path + "/../models"; i.ID = id(i.Path) },
	} {
		bad := item
		mutate(&bad)
		if ManualAllowed(bad) {
			t.Fatal("forged item accepted")
		}
	}
	if err := os.Rename(path, path+"-copy"); err != nil {
		t.Fatal(err)
	}
	forged := item
	forged.Path, forged.ID = path+"-copy", id(path+"-copy")
	if ManualAllowed(forged) {
		t.Fatal("unknown path accepted")
	}
	if err := os.Symlink(path+"-copy", path); err != nil {
		t.Fatal(err)
	}
	if ManualAllowed(item) {
		t.Fatal("root symlink accepted")
	}
}

func TestManualFingerprint(t *testing.T) {
	home := testHome(t)
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".cache/codex-runtimes")
	child := filepath.Join(path, "runtime/node_modules/tool/main.js")
	file(t, child, "sample")
	outside := filepath.Join(home, "separate")
	file(t, filepath.Join(outside, ".git/HEAD"), "test")
	if err := os.Symlink(outside, filepath.Join(path, "runtime/linked")); err != nil {
		t.Fatal(err)
	}
	item := discover(t, home)[path]
	got, err := ManualFingerprint(t.Context(), home, item)
	if err != nil || got == [32]byte{} {
		t.Fatalf("bundled dependency rejected: %v", err)
	}
	if again, err := ManualFingerprint(t.Context(), home, item); err != nil || again != got {
		t.Fatalf("unstable fingerprint: %v", err)
	}
	file(t, child, "change")
	stamp := time.Unix(item.Modified, 0)
	if err := os.Chtimes(child, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if next, err := ManualFingerprint(t.Context(), home, item); err == nil && next == got {
		t.Fatal("same-size edit accepted")
	}
}

func TestManualRejectsGit(t *testing.T) {
	for _, marker := range []string{".git", "runtime/.git/HEAD", "runtime/node_modules/example/.git", "repo/HEAD"} {
		t.Run(marker, func(t *testing.T) {
			home := testHome(t)
			t.Setenv("HOME", home)
			path := filepath.Join(home, ".cache/codex-runtimes")
			file(t, filepath.Join(path, marker), "fixture")
			if strings.HasPrefix(marker, "repo/") {
				file(t, filepath.Join(path, "repo/objects/a"), "object")
				file(t, filepath.Join(path, "repo/refs/a"), "ref")
			}
			item := discover(t, home)[path]
			if _, err := ManualFingerprint(t.Context(), home, item); err == nil {
				t.Fatal("Git checkout or bare repository accepted")
			}
		})
	}
}
