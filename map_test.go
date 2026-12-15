package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"kuri/internal/advice"
	"kuri/internal/scan"
)

func mapFixture(t *testing.T) *app {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	a := newApp(t.Context(), home, t.TempDir())
	t.Cleanup(a.clearMaps)
	return a
}

func mapFiles(t *testing.T, home string, files map[string]int) {
	t.Helper()
	for rel, size := range files {
		path := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func awaitMap(t *testing.T, a *app, path string, refresh bool) mapSnapshot {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		v, err := a.mapState(path, refresh)
		if err != nil {
			t.Fatal(err)
		}
		s := v.(mapSnapshot)
		if s.Done {
			if s.Error != "" || s.Completed != s.Total {
				t.Fatalf("incomplete state %+v", s)
			}
			return s
		}
		refresh = false
		time.Sleep(time.Millisecond)
	}
	t.Fatal("map did not complete")
	return mapSnapshot{}
}

func TestMapPrivacyAndCache(t *testing.T) {
	a := mapFixture(t)
	mapFiles(t, a.home, map[string]int{
		"Desktop/file": 4096, "Documents/file": 4096, "Downloads/file": 4096,
		"Library/Mail/ignored": 4096, "Library/CloudStorage/ignored": 4096,
		"Library/Caches/small": 4096, ".hidden/.git/objects/large": 16384,
		"Kiri/not-local": 4096, "regular": 8192,
	})
	if err := os.Symlink(a.home+"/.hidden", a.home+"/alias"); err != nil {
		t.Fatal(err)
	}
	s := awaitMap(t, a, "", false)
	if s.Root.Path != a.home || s.Root.Files != 3 || s.Total != 6 || len(s.Root.Children) != 6 {
		t.Fatalf("unexpected totals %+v", s)
	}
	want := []string{".hidden", "regular", "Library", "Desktop", "Documents", "Downloads"}
	for i, c := range s.Root.Children {
		if c.Name != want[i] || c.Path != filepath.Join(a.home, c.Name) || len(c.Children) != 0 ||
			(i >= 3 && (c.Size != 0 || c.Files != 0)) {
			t.Fatalf("unexpected child %d: %+v", i, c)
		}
	}
	if d := awaitMap(t, a, a.home+"/Documents", false); d.Root.Files != 1 || d.Root.Size == 0 {
		t.Fatalf("explicit drill-down failed %+v", d)
	}
	mapFiles(t, a.home, map[string]int{"new": 4096})
	if awaitMap(t, a, a.home, false).Root.Files != 3 || awaitMap(t, a, "", true).Root.Files != 4 {
		t.Fatal("cache refresh failed")
	}
	a.inspection.Lock()
	a.trees[a.home].state.Finished = time.Now().Add(-24 * time.Hour).Unix()
	a.inspection.Unlock()
	mapFiles(t, a.home, map[string]int{"newer": 4096})
	if awaitMap(t, a, "", false).Root.Files != 4 {
		t.Fatal("a tab switch must not rescan an old snapshot")
	}
	a.clearMaps()
	if awaitMap(t, a, "", false).Root.Files != 5 {
		t.Fatal("map not updated after cache invalidation")
	}
}

func TestMapLocalPaths(t *testing.T) {
	a := mapFixture(t)
	mapFiles(t, a.home, map[string]int{"folder/file": 4096, "Kiri/file": 4096})
	if err := os.Symlink(a.home+"/folder", a.home+"/alias"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "..", a.home + "/../dir", a.home + "/alias", a.home + "/alias/file",
		a.home + "/Kiri", a.home + "/kiri/file", a.home + "/missing", a.home + "-elsewhere", a.home + "/bad\x00"} {
		if _, err := a.mapState(path, false); !errors.Is(err, errMapPath) {
			t.Errorf("map accepted %q", path)
		}
		if err := a.reveal(request{Path: path}); !errors.Is(err, errMapPath) {
			t.Errorf("reveal accepted %q", path)
		}
	}
	a.items["item"] = advice.Item{Path: a.home + "/alias"}
	for _, input := range []request{{ID: "missing"}, {ID: "item"}, {ID: "item", Path: a.home + "/folder"}} {
		if !errors.Is(a.reveal(input), errMapPath) {
			t.Error("unsafe item reveal")
		}
	}
	if _, err := a.mapState(a.home+"/folder/file", false); err == nil {
		t.Error("regular file accepted as a directory")
	}
}

func TestMapNavigationAndReplacement(t *testing.T) {
	a := mapFixture(t)
	dir := a.home + "/folder"
	mapFiles(t, a.home, map[string]int{"folder/child/file": 4096})
	initial := awaitMap(t, a, dir, false)
	if initial.Finished <= 0 || initial.Finished > time.Now().Unix() {
		t.Fatal("missing or invalid snapshot timestamp")
	}
	awaitMap(t, a, dir+"/child", false)
	mapFiles(t, a.home, map[string]int{"folder/new": 4096})
	if back := awaitMap(t, a, dir, false); back.Finished != initial.Finished || back.Root.Files != 1 {
		t.Fatal("returning to a directory rescanned it or changed its timestamp")
	}
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	mapFiles(t, a.home, map[string]int{"folder/new": 4096, "folder/second": 4096})
	if current := awaitMap(t, a, dir, false); current.Root.Files != 2 || current.Root.Inode == initial.Root.Inode {
		t.Fatal("returned an old directory after replacement")
	}
}

func TestMapKeepsRecentParentWhileDrillingDown(t *testing.T) {
	a := mapFixture(t)
	mapFiles(t, a.home, map[string]int{"folder/child/file": 4096})
	pending := func(path string, touched time.Time) context.Context {
		root, err := a.localEntry(path)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		a.trees[path] = &mapJob{state: mapSnapshot{Root: root}, cancel: cancel, touched: touched}
		return ctx
	}
	home := pending(a.home, time.Now().Add(-time.Minute))
	parent := pending(a.home+"/folder", time.Now())
	awaitMap(t, a, a.home+"/folder/child", false)
	if home.Err() == nil || parent.Err() != nil {
		t.Fatal("expected one warm parent job alongside the current directory")
	}
	awaitMap(t, a, a.home+"/folder", true)
	if parent.Err() == nil {
		t.Fatal("manual refresh did not supersede pending work")
	}
}

func TestMapEvictsLeastRecentlyVisited(t *testing.T) {
	a := mapFixture(t)
	for i := 0; i <= mapLimit; i++ {
		if err := os.Mkdir(filepath.Join(a.home, fmt.Sprint(i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for i := range mapLimit {
		awaitMap(t, a, filepath.Join(a.home, fmt.Sprint(i)), false)
	}
	awaitMap(t, a, a.home+"/0", false)
	awaitMap(t, a, filepath.Join(a.home, fmt.Sprint(mapLimit)), false)
	a.inspection.Lock()
	defer a.inspection.Unlock()
	if len(a.trees) != mapLimit || a.trees[a.home+"/0"] == nil || a.trees[a.home+"/1"] != nil {
		t.Fatal("unexpected directory eviction")
	}
}

func TestMapConcurrentPolling(t *testing.T) {
	a := mapFixture(t)
	mapFiles(t, a.home, map[string]int{"a/file": 100, "b/file": 200})
	old, cancel := context.WithCancel(t.Context())
	a.trees[a.home+"/a"] = &mapJob{cancel: cancel}
	var g sync.WaitGroup
	for range 12 {
		g.Go(func() {
			if _, err := a.mapState("", false); err != nil {
				t.Error(err)
			}
		})
	}
	g.Wait()
	if old.Err() == nil {
		t.Fatal("old map still active")
	}
	s := awaitMap(t, a, "", false)
	if s.Total != 2 || len(s.Root.Children) != 2 {
		t.Fatal("lost entries while polling")
	}
	a.clearMaps()
	if len(a.trees) != 0 {
		t.Fatal("map cache not cleared")
	}
}

func TestMapProgress(t *testing.T) {
	a := mapFixture(t)
	mapFiles(t, a.home, map[string]int{"a/file": 100, "b/file": 200, "file": 100})
	var snapshots []mapSnapshot
	_, err := scan.Stream(t.Context(), a.home, nil, func(e scan.Entry, total, completed int) {
		snapshots = append(snapshots, mapSnapshot{Root: e, Total: total, Completed: completed})
	})
	if err != nil || len(snapshots) < 2 || len(snapshots[0].Root.Children) != 3 ||
		snapshots[0].Root.Files != 1 || snapshots[0].Completed != 1 || snapshots[0].Total != 3 ||
		snapshots[len(snapshots)-1].Completed != 3 || snapshots[0].Root.Children[1].Files != 0 {
		t.Fatalf("missing or mutated progress %+v, %v", snapshots, err)
	}
}
