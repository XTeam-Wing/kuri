package advice

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return home
}

func file(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func discover(t *testing.T, home string) map[string]Item {
	t.Helper()
	var mu sync.Mutex
	items := make(map[string]Item)
	err := Discover(t.Context(), home, func(i Item) {
		mu.Lock()
		defer mu.Unlock()
		if _, dup := items[i.Path]; dup {
			t.Errorf("duplicate %q", i.Path)
		}
		items[i.Path] = i
	})
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestAllowlist(t *testing.T) {
	home := testHome(t)
	for _, p := range []string{"Library/Caches/go-build", "Library/pnpm/store", "Documents/stuff", "Library/Application Support/Codex/Local Storage"} {
		file(t, filepath.Join(home, p, "data"), strings.Repeat("z", 8192))
	}
	items := discover(t, home)
	cache := items[filepath.Join(home, "Library/Caches/go-build")]
	if len(items) != 2 || cache.Action != "trash" || cache.Size <= 0 || cache.Score <= 0 || Check(t.Context(), home, cache) != nil {
		t.Fatalf("items %+v", items)
	}
	store := items[filepath.Join(home, "Library/pnpm/store")]
	if store.Action != "reveal" || store.Risk != "keep" {
		t.Fatalf("store %+v", store)
	}
	for _, p := range []string{store.Path, home, filepath.Join(home, "Documents/stuff"), cache.Path + "/../go-build", cache.Path + "/data"} {
		fake := cache
		fake.ID, fake.Path = id(p), p
		if Check(t.Context(), home, fake) == nil {
			t.Errorf("unexpected access %q", p)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if Check(ctx, home, cache) != context.Canceled || Discover(ctx, home, func(Item) { t.Error("cancelled") }) != context.Canceled {
		t.Fatal("cancellation ignored")
	}
}

func TestCatalogHasNoOverlaps(t *testing.T) {
	items := catalog()
	for i, a := range items {
		if !filepath.IsLocal(a.rel) || filepath.Clean(a.rel) != a.rel {
			t.Fatalf("invalid catalog entry %q", a.rel)
		}
		for j, b := range items {
			if i != j && strings.HasPrefix(a.rel+"/", b.rel+"/") {
				t.Fatalf("overlapping entries: %s and %s", a.rel, b.rel)
			}
		}
	}
}

func TestBrowserAndUpdaterPaths(t *testing.T) {
	home := testHome(t)
	want := map[string]string{
		"Library/Caches/Codex/Default/Cache":                                   "trash",
		"Library/Caches/Codex/Default/Partitions/codex-browser-app/Code Cache": "trash",
		"Library/Caches/trivy/db":                                              "trash",
		".local/share/devin/cli/_versions/_download":                           "trash",
		".cache/puppeteer":                                                     "reveal",
		"Library/Caches/com.tencent.xinWeChat/org.sparkle-project.Sparkle":     "reveal",
	}
	for path := range want {
		file(t, filepath.Join(home, path, "fixture"), "test")
	}
	items := discover(t, home)
	if len(items) != len(want) {
		t.Fatalf("unexpected catalog matches %+v", items)
	}
	for path, action := range want {
		item := items[filepath.Join(home, path)]
		if item.Action != action || (Check(t.Context(), home, item) == nil) != (action == "trash") {
			t.Errorf("invalid action for %s: %+v", path, item)
		}
	}
}

func TestSymlinkSwap(t *testing.T) {
	for _, p := range []string{"Library", "Library/Caches/go-build"} {
		t.Run(p, func(t *testing.T) {
			home := testHome(t)
			cache := filepath.Join(home, "Library/Caches/go-build")
			file(t, filepath.Join(cache, "data"), "test")
			item := discover(t, home)[cache]
			if err := Check(t.Context(), home, item); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(home, p)
			if err := os.Rename(path, path+"-old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(path+"-old", path); err != nil {
				t.Fatal(err)
			}
			if Check(t.Context(), home, item) == nil || len(discover(t, home)) != 0 {
				t.Fatal("followed symlink")
			}
		})
	}
}

// All Git operations here are confined to a disposable fixture.
func gitFixture(t *testing.T, repo string, args ...string) {
	t.Helper()
	cmd := exec.Command("/usr/bin/git", args...)
	cmd.Dir = repo
	cmd.Env = []string{"HOME=" + repo, "PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL="}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v %s", args, err, out)
	}
}

func TestWorktreeAndDependencies(t *testing.T) {
	home := testHome(t)
	repo := filepath.Join(home, "Projects/demo")
	tree := filepath.Join(home, ".codex/worktrees/test/demo")
	file(t, filepath.Join(repo, ".gitignore"), "node_modules/\n")
	file(t, filepath.Join(repo, "web/package.json"), "{}")
	file(t, filepath.Join(repo, "pnpm-lock.yaml"), "{}")
	gitFixture(t, repo, "init", "-q", "-b", "main")
	gitFixture(t, repo, "add", ".")
	gitFixture(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "Fixture")
	gitFixture(t, repo, "worktree", "add", "-q", "-b", "test", tree)
	mods := filepath.Join(tree, "web/node_modules")
	file(t, filepath.Join(mods, "pkg/index.js"), "module")
	items := discover(t, home)
	i := items[tree]
	if i.Branch != "test" || i.Action != "reveal" || i.Risk != "keep" || len(items) != 2 {
		t.Fatalf("items %+v", items)
	}
	aged := i
	aged.Modified = time.Now().Add(-45 * 24 * time.Hour).Unix()
	assess(t.Context(), &aged)
	if aged.Risk != "review" || aged.Score <= 0 || aged.Action != "reveal" {
		t.Fatalf("unexpected review %+v", aged)
	}
	dep := items[mods]
	if err := Check(t.Context(), home, dep); err != nil {
		t.Fatalf("dependency %+v: %v", dep, err)
	}
	gitFixture(t, tree, "add", "-f", "web/node_modules/pkg/index.js")
	if Check(t.Context(), home, dep) == nil {
		t.Fatal("allowed tracked dependency")
	}
	items = discover(t, home)
	if len(items) != 1 || !strings.Contains(items[tree].Reason, "未提交") {
		t.Fatalf("dirty worktree %+v", items)
	}
	gitFixture(t, tree, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "Local change")
	items = discover(t, home)
	if !strings.Contains(items[tree].Reason, "未确认并入") {
		t.Fatalf("unmerged branch %+v", items[tree])
	}
}
