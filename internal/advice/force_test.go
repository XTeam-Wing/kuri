package advice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestForceExactKnownDirectories(t *testing.T) {
	home := testHome(t)
	f := filepath.Join(home, ".codex/worktrees/empty")
	if err := os.MkdirAll(f, 0700); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"Library/Caches/go-build", ".cache/modelscope/models", "Library/pnpm/store"} {
		file(t, filepath.Join(home, rel, "fixture"), "data")
	}
	items := discover(t, home)
	if len(items) != 4 {
		t.Fatal(len(items))
	}
	for _, item := range items {
		item.Active = "置顶"
		item.Risk = "keep"
		item.Profile = "blocked"
		if id, err := ForceTarget(t.Context(), home, item); err != nil || id != "" {
			t.Fatalf("ordinary item %s returned %q: %v", item.Name, id, err)
		}
		if RemoveForcedTree(t.Context(), home, item, "invalid") == nil {
			t.Fatal("ordinary directory exposed as checkout")
		}
		if _, err := os.Stat(item.Path); err != nil {
			t.Fatal(err)
		}
	}
	file(t, filepath.Join(f, "linked", ".git"), "placeholder")
	if _, err := ForceTarget(t.Context(), home, items[f]); err == nil {
		t.Fatal("new checkout accepted as remnant")
	}
	item := items[filepath.Join(home, "Library/Caches/go-build")]
	for _, mutate := range []func(*Item){
		func(i *Item) { i.Inode++ }, func(i *Item) { i.Device++ }, func(i *Item) { i.Group = "docker" },
		func(i *Item) { i.Path += "/../go-build"; i.ID = id(i.Path) }, func(i *Item) { i.Name = "Other" },
		func(i *Item) { i.ID = "unknown" },
	} {
		altered := item
		mutate(&altered)
		if _, err := ForceTarget(t.Context(), home, altered); err == nil {
			t.Fatal("forged target")
		}
	}
	if err := os.Rename(item.Path, item.Path+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(item.Path+".moved", item.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := ForceTarget(t.Context(), home, item); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestForceCheckoutWithLockAndChanges(t *testing.T) {
	f := newTreeFixture(t)
	other := filepath.Join(f.home, "Projects", "second")
	gitFixture(t, f.main, "worktree", "add", "--detach", other)
	gitFixture(t, f.main, "worktree", "lock", "--reason", "hold", f.tree)
	file(t, filepath.Join(f.tree, "package.json"), "changed")
	file(t, filepath.Join(f.tree, "pending"), "untracked")
	file(t, filepath.Join(f.tree, "private/notes"), "ignored")
	file(t, filepath.Join(f.tree, "node_modules/pkg/test.js"), "contents")
	items := discover(t, f.home)
	item := items[f.tree]
	item.Active = "关联会话"
	item.Profile = "blocked"
	ctx := t.Context()
	modules := items[filepath.Join(f.tree, "node_modules")]
	if got, err := ForceTarget(ctx, f.home, modules); got != "" || err != nil {
		t.Fatalf("dependency %s: %v", modules.Name, err)
	}
	token, err := ForceTarget(ctx, f.home, item)
	if err != nil || token == "" {
		t.Fatalf("locked checkout: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := RemoveForcedTree(canceled, f.home, item, token); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	if RemoveForcedTree(ctx, f.home, item, "") == nil || RemoveForcedTree(ctx, f.home, item, "wrong") == nil {
		t.Fatal("identity mismatch accepted")
	}
	if err := RemoveForcedTree(ctx, f.home, item, token); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(f.tree); !os.IsNotExist(err) {
		t.Fatal("checkout remains")
	}
	if RemoveForcedTree(ctx, f.home, item, token) == nil {
		t.Fatal("replay")
	}
	if _, err := git(ctx, f.main, "show-ref", "--verify", "refs/heads/completed"); err != nil {
		t.Fatal("branch deleted")
	}
	for _, path := range []string{other, f.main} {
		if content, err := os.ReadFile(filepath.Join(path, "package.json")); err != nil || string(content) != "{}" {
			t.Fatal("unrelated file changed")
		}
	}
	reg := readRegistry(ctx, f.main)
	if reg == nil || len(reg.linked) != 1 || reg.linked[other].stale || reg.linked[other].head == "" {
		t.Fatal("registry corrupted")
	}
}

func TestForcedTreeRejectChangedRegistration(t *testing.T) {
	for _, mode := range []string{"head", "branch", "backlink", "nested", "main", "replacement", "copied"} {
		t.Run(mode, func(t *testing.T) {
			f := newTreeFixture(t)
			item := discover(t, f.home)[f.tree]
			token, err := ForceTarget(t.Context(), f.home, item)
			if err != nil || token == "" {
				t.Fatal(err)
			}
			switch mode {
			case "head":
				gitFixture(t, f.tree, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "After review")
			case "branch":
				gitFixture(t, f.tree, "switch", "-qc", "same-commit")
			case "backlink":
				admin := gitPointer(filepath.Join(f.tree, ".git"), "gitdir: ")
				file(t, filepath.Join(admin, "gitdir"), filepath.Join(f.main, ".git")+"\n")
			case "nested":
				nested := filepath.Join(f.tree, "nested")
				gitFixture(t, f.main, "worktree", "add", "--detach", nested)
				if err := os.Rename(filepath.Join(nested, ".git"), filepath.Join(f.home, "marker")); err != nil {
					t.Fatal(err)
				}
			case "main":
				st, err := os.Lstat(f.main)
				if err != nil {
					t.Fatal(err)
				}
				item.Path = f.main
				item.ID = id(f.main)
				item.Origin = owner(f.home, f.main)
				item.Name = st.Name()
				item.Inode = st.Sys().(*syscall.Stat_t).Ino
			case "replacement":
				if err := os.Rename(f.tree, f.tree+"-away"); err != nil {
					t.Fatal(err)
				}
				file(t, filepath.Join(f.tree, ".git"), "new directory")
			case "copied":
				other := filepath.Join(f.home, "Code", "second")
				gitFixture(t, f.main, "worktree", "add", "--detach", other)
				marker, err := os.ReadFile(filepath.Join(other, ".git"))
				if err != nil {
					t.Fatal(err)
				}
				file(t, filepath.Join(f.tree, ".git"), string(marker))
			}
			if err := RemoveForcedTree(t.Context(), f.home, item, token); err == nil {
				t.Fatal("accepted unsafe tree")
			}
			for _, path := range []string{f.main, f.tree} {
				if _, err := os.Lstat(path); err != nil {
					t.Fatal("removed unrelated checkout")
				}
			}
		})
	}
}

func TestForcedDetachedCheckoutInsideMain(t *testing.T) {
	f := newTreeFixture(t)
	detached := filepath.Join(f.main, ".worktrees", "old copy")
	gitFixture(t, f.main, "worktree", "add", "--detach", detached)
	item := discover(t, f.home)[detached]
	if item.Branch != "分离 HEAD" {
		t.Fatal("expected detached checkout")
	}
	key, err := ForceTarget(t.Context(), f.home, item)
	if err != nil || key == "" {
		t.Fatalf("detached identity: %v", err)
	}
	if err := RemoveForcedTree(t.Context(), f.home, item, key); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(detached); !os.IsNotExist(err) {
		t.Fatal("detached checkout remains")
	}
	if !ordinary(filepath.Join(f.main, "package.json")) || !ordinary(filepath.Join(f.tree, "package.json")) {
		t.Fatal("affected another checkout")
	}
}
