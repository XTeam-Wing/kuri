package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"kuri/internal/advice"
)

func worktreeFixture(t *testing.T) (*app, advice.Item) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(home, "Code", "main")
	tree := filepath.Join(home, ".codex", "worktrees", "example", "feature")
	store := filepath.Join(home, "store")
	for _, path := range []string{repo, store, filepath.Join(home, ".Trash")} {
		if err = os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		command := exec.Command("/usr/bin/git", args...)
		command.Dir = repo
		command.Env = []string{"HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "PATH=/usr/bin:/bin", "GIT_ALLOW_PROTOCOL="}
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
	}
	git("init", "-q", "-b", "main")
	git("-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "initial")
	git("worktree", "add", "-q", "-b", "feature", tree)
	old := time.Now().Add(-12 * 24 * time.Hour)
	if err = filepath.WalkDir(tree, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, old, old)
	}); err != nil {
		t.Fatal(err)
	}
	instance := newApp(t.Context(), home, store)
	instance.loadUsage = idleUsage
	instance.last.Schema = 2
	instance.move = func(string) (string, error) { t.Fatal("must not use the generic trash handler"); return "", nil }
	var item advice.Item
	if err = advice.Discover(t.Context(), home, func(candidate advice.Item) {
		if candidate.Path == tree {
			item = candidate
		}
	}); err != nil {
		t.Fatal(err)
	}
	item = annotate(item, idleUsage(t.Context(), home), time.Now())
	instance.items[item.ID] = item
	return instance, item
}

func TestTreeConfirmationAndRestore(t *testing.T) {
	instance, item := worktreeFixture(t)
	tree := item.Path
	permit, err := instance.previewTree(t.Context(), item.ID)
	if err != nil || !permit.Movable {
		t.Fatalf("preview %v: %v", permit, err)
	}
	input := request{ID: item.ID, Path: item.Path, Confirm: "wrong"}
	if instance.archiveTree(t.Context(), input) == nil {
		t.Fatal("wrong confirmation accepted")
	}
	input.Confirm = permit.Ticket
	if err = instance.archiveTree(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	if instance.archiveTree(t.Context(), input) == nil {
		t.Fatal("replayed confirmation")
	}
	persisted := newApp(t.Context(), instance.home, instance.store)
	persisted.loadUsage = idleUsage
	if len(persisted.history) != 1 || !persisted.history[0].Worktree {
		t.Fatal("missing recovery record")
	}
	if err = persisted.restore(persisted.history[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(tree, ".git")); err != nil {
		t.Fatal(err)
	}
}
