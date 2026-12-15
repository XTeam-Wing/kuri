package advice

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIncrementalScan(t *testing.T) {
	home := testHome(t)
	root := filepath.Join(home, ".npm/_cacache")
	payload := filepath.Join(root, "a", "b", "c")
	file(t, payload, "hello")
	var cache Index
	run := func(dirty []string, full bool, want int) Item {
		t.Helper()
		var items []Item
		count, err := cache.Refresh(t.Context(), home, dirty, full, func(item Item) { items = append(items, item) })
		if err != nil || count != want || len(items) != 1 {
			t.Fatalf("count %d want %d rows %d err %v", count, want, len(items), err)
		}
		return items[0]
	}
	first := run(nil, true, 0)
	if item := run([]string{root + "-other"}, false, 1); item != first {
		t.Fatal("reused item differs")
	}
	file(t, filepath.Join(root, "a", "b", "extra"), "more")
	changed := run([]string{filepath.Dir(payload)}, false, 0)
	if changed.Files != 2 || changed.Size <= first.Size {
		t.Fatal("missed nested update")
	}
	run(nil, false, 1)
	run([]string{filepath.Dir(root)}, false, 0)
	run(nil, true, 0)
	if err := os.Rename(root, root+"-replaced"); err != nil {
		t.Fatal(err)
	}
	file(t, payload, "new")
	if after := run(nil, false, 0); after.Files != 1 {
		t.Fatal("directory identity not refreshed")
	}
}

func TestCodexEmptyMarkers(t *testing.T) {
	home := testHome(t)
	root := filepath.Join(home, ".codex/worktrees/empty")
	file(t, filepath.Join(root, ".codex-worktree-name"), "")
	items := discover(t, home)
	item := items[root]
	if len(items) != 1 || item.Action != "reveal" || item.Risk != "keep" || item.Origin != "Codex" || item.Size != 0 {
		t.Fatalf("empty tree not protected: %+v", item)
	}
}
