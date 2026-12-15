package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuri/internal/advice"
)

const (
	goCache   = "Library/Caches/go-build"
	npmCache  = ".npm/_cacache"
	pnpmStore = "Library/pnpm/store"
)

// Every app in these tests uses a disposable home and a fake move function.
// Neither the operating system's Trash API nor the user's directories are used.
func openTrashTestApp(t *testing.T, home string) *app {
	t.Helper()
	instance := newApp(t.Context(), home, filepath.Join(home, "test-store"))
	instance.loadUsage = idleUsage
	instance.move = func(src string) (string, error) {
		if src != filepath.Join(home, goCache) && src != filepath.Join(home, npmCache) {
			t.Fatalf("unexpected move request for %q", src)
		}
		dest := filepath.Join(home, ".Trash", filepath.Base(src))
		if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
			return "", os.ErrExist
		}
		return dest, os.Rename(src, dest)
	}
	return instance
}

func trashFixture(t *testing.T) (*app, map[string]advice.Item) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"test-store", ".Trash", goCache, npmCache, pnpmStore} {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
		if rel != "test-store" && rel != ".Trash" {
			if err := os.WriteFile(filepath.Join(p, "payload"), []byte(rel), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	instance := openTrashTestApp(t, home)
	found := map[string]advice.Item{}
	idle := idleUsage(t.Context(), home)
	err = advice.Discover(t.Context(), home, func(item advice.Item) {
		item = annotate(item, idle, time.Now())
		rel, _ := filepath.Rel(home, item.Path)
		instance.mu.Lock()
		found[rel] = item
		instance.items[item.ID] = item
		instance.mu.Unlock()
	})
	if err != nil || len(found) != 3 || found[goCache].ID == "" || found[npmCache].ID == "" || found[pnpmStore].ID == "" {
		t.Fatalf("fixture discovery: %v %+v", err, found)
	}
	instance.last.Schema = 2
	instance.last.Finished = 100
	instance.saveScan()
	return instance, found
}

func trashRequest(items ...advice.Item) request {
	r := request{Confirm: "trash"}
	for _, i := range items {
		r.IDs = append(r.IDs, i.ID)
	}
	return r
}

func assertPayload(t *testing.T, path, expected string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(path, "payload"))
	if err != nil || string(data) != expected {
		t.Fatalf("payload at %q: %q %v", path, data, err)
	}
}

func moveFixture(t *testing.T, instance *app, item advice.Item) receipt {
	t.Helper()
	got, err := instance.trash(t.Context(), trashRequest(item))
	if err != nil || got.Moved != 1 || len(got.Failed) != 0 || instance.busy || len(instance.history) != 1 {
		t.Fatalf("move: %+v %v", got, err)
	}
	rec := instance.history[0]
	if rec.Path != item.Path || rec.Inode == 0 || rec.When == 0 || rec.Restored != 0 || rec.Size != item.Size || rec.ID == "" {
		t.Fatalf("receipt: %+v", rec)
	}
	return rec
}

func TestTrashRestoreAcrossRestart(t *testing.T) {
	instance, items := trashFixture(t)
	item := items[goCache]
	rec := moveFixture(t, instance, item)
	if _, err := os.Lstat(item.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source remains: %v", err)
	}
	assertPayload(t, rec.Destination, goCache)
	reloaded := openTrashTestApp(t, instance.home)
	if _, ok := reloaded.items[item.ID]; ok || len(reloaded.history) != 1 || reloaded.history[0] != rec {
		t.Fatal("stale scan or missing receipt after restart")
	}
	if err := reloaded.restore(rec.ID); err != nil {
		t.Fatal(err)
	}
	assertPayload(t, item.Path, goCache)
	if _, err := os.Lstat(rec.Destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination remains: %v", err)
	}
	reloaded = openTrashTestApp(t, instance.home)
	if len(reloaded.history) != 1 || reloaded.history[0].Restored == 0 || reloaded.last.Finished != 0 {
		t.Fatal("restore state not persisted")
	}
	if reloaded.restore(rec.ID) == nil || reloaded.restore("unknown") == nil {
		t.Fatal("accepted duplicate or unknown receipt")
	}
}

func TestRestoreNeverOverwrites(t *testing.T) {
	instance, items := trashFixture(t)
	rec := moveFixture(t, instance, items[goCache])
	if err := os.Mkdir(rec.Path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rec.Path, "payload"), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if instance.restore(rec.ID) == nil || instance.history[0].Restored != 0 {
		t.Fatal("restored over replacement")
	}
	assertPayload(t, rec.Path, "replacement")
	assertPayload(t, rec.Destination, goCache)
}

func TestTrashSelectionGuards(t *testing.T) {
	instance, items := trashFixture(t)
	a, b := items[goCache], items[pnpmStore]
	nested := a
	nested.ID, nested.Path = "nested", filepath.Join(a.Path, "nested")
	instance.items[nested.ID] = nested
	for _, r := range []request{
		{}, {IDs: []string{a.ID}}, {IDs: []string{"missing"}, Confirm: "trash"},
		trashRequest(a, a), trashRequest(a, b), trashRequest(a, nested), trashRequest(nested, a),
	} {
		result, err := instance.trash(t.Context(), r)
		if err == nil || result.Moved != 0 || instance.busy || len(instance.history) != 0 {
			t.Fatalf("accepted %+v", r)
		}
	}
	instance.last.Scanning = true
	if _, err := instance.trash(t.Context(), trashRequest(a)); err == nil {
		t.Fatal("accepted during scan")
	}
	assertPayload(t, a.Path, goCache)
	assertPayload(t, b.Path, pnpmStore)
}

func TestTrashPartialFailure(t *testing.T) {
	instance, items := trashFixture(t)
	stale, valid := items[goCache], items[npmCache]
	if err := os.WriteFile(filepath.Join(stale.Path, "new-file"), []byte(strings.Repeat("x", 8192)), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := instance.trash(t.Context(), trashRequest(stale, valid))
	if err != nil || result.Moved != 1 || len(result.Failed) != 1 || instance.busy {
		t.Fatalf("partial: %+v %v", result, err)
	}
	reloaded := openTrashTestApp(t, instance.home)
	if len(reloaded.history) != 1 || reloaded.history[0].Path != valid.Path || reloaded.items[stale.ID] != stale {
		t.Fatalf("inconsistent history or pending items %+v", reloaded.history)
	}
	assertPayload(t, stale.Path, goCache)
	assertPayload(t, reloaded.history[0].Destination, npmCache)
}

func TestTrashHistoryOrderAndRetry(t *testing.T) {
	instance, items := trashFixture(t)
	a, b := items[goCache], items[npmCache]
	fakeMove := instance.move
	instance.move = func(path string) (string, error) {
		if path == b.Path {
			return "", os.ErrPermission
		}
		return fakeMove(path)
	}
	result, err := instance.trash(t.Context(), trashRequest(a, b))
	if err != nil || result.Moved != 1 || len(result.Failed) != 1 || instance.busy {
		t.Fatalf("move errors %+v %v", result, err)
	}
	assertPayload(t, b.Path, npmCache)
	reloaded := openTrashTestApp(t, instance.home)
	result, err = reloaded.trash(t.Context(), trashRequest(b))
	if err != nil || result.Moved != 1 || len(result.Failed) != 0 {
		t.Fatalf("retry %+v %v", result, err)
	}
	history := openTrashTestApp(t, instance.home).state().History
	if len(history) != 2 || history[0].Path != b.Path || history[1].Path != a.Path || history[0].ID == history[1].ID {
		t.Fatalf("unexpected receipt order %+v", history)
	}
}

func TestTrashRejectsForgedOrRedirectedPath(t *testing.T) {
	instance, items := trashFixture(t)
	a := items[goCache]
	forged := items[pnpmStore]
	forged.Action, forged.Risk, forged.Profile = "trash", "low", "safe"
	instance.items[forged.ID] = forged
	origParent := filepath.Dir(a.Path)
	if err := os.Rename(origParent, origParent+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(origParent+".original", origParent); err != nil {
		t.Fatal(err)
	}
	instance.move = func(path string) (string, error) { t.Fatalf("attempted move %q", path); return "", os.ErrPermission }
	result, err := instance.trash(t.Context(), trashRequest(a, forged))
	if err != nil || result.Moved != 0 || len(result.Failed) != 2 || len(instance.history) != 0 {
		t.Fatalf("unsafe result %+v %v", result, err)
	}
	assertPayload(t, a.Path, goCache)
	assertPayload(t, forged.Path, pnpmStore)
}

func TestRestoreRejectsChangedPaths(t *testing.T) {
	for _, test := range []string{"outside home", "outside trash", "symlink parent", "symlink trash", "noncanonical destination", "different inode"} {
		t.Run(test, func(t *testing.T) {
			instance, items := trashFixture(t)
			rec := moveFixture(t, instance, items[goCache])
			saved := &instance.history[0]
			source := rec.Destination
			switch test {
			case "outside home":
				saved.Path = filepath.Join(t.TempDir(), "outside")
			case "outside trash":
				saved.Destination = filepath.Join(instance.home, "different")
				if err := os.Rename(source, saved.Destination); err != nil {
					t.Fatal(err)
				}
				source = saved.Destination
			case "noncanonical destination":
				saved.Destination = filepath.Dir(source) + "/./" + filepath.Base(source)
			case "symlink parent", "symlink trash":
				parent := filepath.Dir(rec.Path)
				if test == "symlink trash" {
					parent = filepath.Dir(rec.Destination)
				}
				if err := os.Rename(parent, parent+".original"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(parent+".original", parent); err != nil {
					t.Fatal(err)
				}
			case "different inode":
				source = rec.Destination + ".original"
				if err := os.Rename(rec.Destination, source); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(rec.Destination, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if instance.restore(rec.ID) == nil || saved.Restored != 0 {
				t.Fatal("accepted changed path")
			}
			assertPayload(t, source, goCache)
		})
	}
}
