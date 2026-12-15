package advice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func inventoryRepo(t *testing.T, home, rel string) string {
	t.Helper()
	repo := filepath.Join(home, rel)
	file(t, filepath.Join(repo, "fixture"), "example")
	gitFixture(t, repo, "init", "-q", "-b", "main")
	gitFixture(t, repo, "add", "fixture")
	gitFixture(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "Initial")
	return repo
}

func inventoryByPath(t *testing.T, home string, items ...Item) map[string]WorkspaceEntry {
	t.Helper()
	list, err := Inventory(t.Context(), home, items)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]WorkspaceEntry{}
	for _, e := range list {
		if _, ok := out[e.Path]; ok {
			t.Fatalf("duplicate %q", e.Path)
		}
		out[e.Path] = e
	}
	return out
}

func TestInventoryUsesGitNotPrefix(t *testing.T) {
	home := testHome(t)
	t.Setenv("HOME", home)
	main := inventoryRepo(t, home, "Code/example")
	separate := inventoryRepo(t, home, "Code/example-other")
	tree := filepath.Join(home, "Code/unrelated-name")
	second := filepath.Join(home, "Projects/comparison")
	gitFixture(t, main, "worktree", "add", "-q", "-b", "feature/docs-preview", tree)
	gitFixture(t, main, "worktree", "add", "-q", "-b", "test", second)
	gitFixture(t, second, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-q", "--allow-empty", "-m", "Second")
	gitFixture(t, main, "worktree", "lock", second)
	file(t, filepath.Join(tree, "pending"), "untracked")
	plain := filepath.Join(home, "Code/example-source")
	file(t, filepath.Join(plain, "subdir", "file"), "test")
	snapshot := discover(t, home)[tree]
	snapshot.Purpose = "文档预览"
	entries := inventoryByPath(t, home, snapshot)
	if len(entries) != 5 {
		t.Fatalf("got %d entries", len(entries))
	}
	if e := entries[main]; e.Type != "主仓库" || e.Primary != main || !e.Main || e.ID != "" || e.Size != 0 || e.Private != 0 {
		t.Fatalf("main %+v", e)
	}
	if e := entries[separate]; e.Type != "独立仓库" || e.Primary != separate || e.Registered || e.Linked || e.Main {
		t.Fatalf("independent %+v", e)
	}
	if e := entries[tree]; e.Type != "关联工作树" || !e.Registered || !e.Linked || e.Primary != main || e.Project != "example" ||
		e.Head == "" || e.Head != entries[main].Head || e.Branch != "feature/docs-preview" || !e.Dirty || e.ID != snapshot.ID || e.ID == "" ||
		e.Purpose != snapshot.Purpose || e.Size != snapshot.Size || e.Private != snapshot.Private || !strings.Contains(e.Source, "同一提交") {
		t.Fatalf("linked %+v", e)
	}
	if e := entries[second]; !e.Registered || e.ID != "" || e.Head == entries[main].Head || e.Primary != main || !strings.Contains(e.Source, "不同") {
		t.Fatalf("locked %+v", e)
	}
	if e := entries[plain]; e.Type != "普通目录" || e.Primary != "" || e.Project != "" || e.ID != "" {
		t.Fatalf("ordinary %+v", e)
	}
	snapshot.Inode++
	if e := inventoryByPath(t, home, snapshot)[tree]; !e.Registered || e.ID != "" || e.Size != 0 || e.Purpose != "" {
		t.Fatalf("reused stale snapshot %+v", e)
	}
}

func TestInventoryRejectsBrokenRegistration(t *testing.T) {
	home := testHome(t)
	t.Setenv("HOME", home)
	main := inventoryRepo(t, home, "Code/example")
	real := filepath.Join(home, "Projects/actual")
	gitFixture(t, main, "worktree", "add", "-q", "--detach", real)
	fake := filepath.Join(home, "Code/example-copy")
	admin, err := git(t.Context(), real, "rev-parse", "--absolute-git-dir")
	if err != nil {
		t.Fatal(err)
	}
	file(t, filepath.Join(fake, ".git"), "gitdir: "+admin+"\n")
	entries := inventoryByPath(t, home)
	if e := entries[real]; !e.Registered || e.Primary != main || e.Branch != "分离 HEAD" || e.ID != "" {
		t.Fatalf("detached %+v", e)
	}
	if e := entries[fake]; e.Type != "登记异常" || e.Primary != "" || e.Registered || e.ID != "" {
		t.Fatalf("forged %+v", e)
	}
	if err := os.Rename(filepath.Join(real, ".git"), filepath.Join(real, "marker")); err != nil {
		t.Fatal(err)
	}
	if e := inventoryByPath(t, home)[real]; e.Type != "登记异常" || e.Registered || e.Primary != "" {
		t.Fatalf("stale registry %+v", e)
	}
}

func TestInventoryScopeAndCancellation(t *testing.T) {
	home := testHome(t)
	t.Setenv("HOME", home)
	file(t, filepath.Join(home, "Library/Application Support/Kuri/workspaces.json"), `["Team/src"]`)
	first := inventoryRepo(t, home, "Code/matching")
	second := inventoryRepo(t, home, "Team/src/matching")
	for _, name := range []string{"node_modules", "vendor", "build", "target", ".hidden", "credentials", "private", "secret-cache", "dist"} {
		file(t, filepath.Join(home, "Code", name, "ignored"), "example")
	}
	if err := os.Symlink(first, filepath.Join(home, "Code", "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(first), filepath.Join(home, "Developer")); err != nil {
		t.Fatal(err)
	}
	entries := inventoryByPath(t, home)
	if len(entries) != 2 || entries[first].Project == entries[second].Project || entries[first].Primary != first || entries[second].Primary != second {
		t.Fatalf("bad scope %+v", entries)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Inventory(ctx, home, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}
