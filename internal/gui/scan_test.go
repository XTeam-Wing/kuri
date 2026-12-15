package gui

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuri/internal/advice"
)

// Drive publication directly. No watcher, indexing goroutine or engine is
// started, and even the on-disk snapshot lives in a disposable directory.
func pendingScan(t *testing.T) (*app, scanRun, context.Context) {
	t.Helper()
	a := newApp(t.Context(), t.TempDir(), t.TempDir())
	prior := advice.Item{ID: "cache", Path: filepath.Join(a.home, "cache"), Name: "Go 构建缓存", Group: "cache",
		Action: "trash", Risk: "low", Inode: 42, Size: 3e9, Private: 2e9,
		AI: "缓存用于复用编译产物，移走后会增加编译时间。", Method: "generated", Provider: "minimax", AICache: "fixture"}
	a.items[prior.ID] = prior
	a.items["gone"] = advice.Item{ID: "gone", Group: "ai"}
	a.last = snapshot{Schema: snapshotSchema, Started: 100, Finished: 120, Reused: 2, Docker: "previous engine"}
	a.saveScan()
	if a.last.Error != "" {
		t.Fatal(a.last.Error)
	}
	a.generation = 4
	run := scanRun{generation: a.generation, started: time.Now().Add(-time.Second), previous: maps.Clone(a.items), docker: a.last.Docker}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	a.cancel = cancel
	a.dockerAt = run.started.Add(-time.Minute)
	a.last.Started, a.last.Scanning, a.last.Docker = run.started.Unix(), true, "pending"
	fresh := prior
	clearSummary(&fresh)
	fresh.Size += 4096
	added := advice.Item{ID: "added", Group: "cache", Action: "trash", Risk: "low", Private: 32, Size: 32, Inode: 43, Path: filepath.Join(a.home, "added")}
	a.scanningItems = map[string]advice.Item{fresh.ID: fresh, added.ID: added}
	added.Profile = "blocked"
	a.items[added.ID] = added
	return a, run, ctx
}

func TestFinishScanIgnoresStaleAndRollsBackCancelled(t *testing.T) {
	a, run, ctx := pendingScan(t)
	snapshotBytes := func() []byte {
		data, err := os.ReadFile(filepath.Join(a.store, snapshotFile))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	original := snapshotBytes()
	current, partial, engineTime := maps.Clone(a.items), maps.Clone(a.scanningItems), a.dockerAt
	old := run
	old.generation--
	old.previous = nil
	a.finishScan(ctx, old, "late engine", false, 899, nil)
	if !a.last.Scanning || a.cancel == nil || a.last.Docker != "pending" ||
		!maps.Equal(a.items, current) || !maps.Equal(a.scanningItems, partial) ||
		a.dockerAt != engineTime || !bytes.Equal(original, snapshotBytes()) {
		t.Fatal("late completion replaced the newer run")
	}
	a.stopScan()
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("current cancellation was lost")
	}
	a.finishScan(ctx, run, "aborted engine", false, 700, context.Canceled)
	if a.last.Scanning || a.cancel != nil || a.scanningItems != nil || a.last.Error == "" ||
		a.last.Finished != 120 || a.last.Reused != 2 || a.last.Docker != run.docker ||
		a.dockerAt != engineTime || !maps.Equal(a.items, run.previous) {
		t.Fatal("cancelled scan leaked partial state")
	}
	if !bytes.Equal(original, snapshotBytes()) {
		t.Fatal("cancellation rewrote the last good snapshot")
	}
	restarted := newApp(t.Context(), a.home, a.store)
	if !maps.Equal(restarted.items, run.previous) || restarted.last.Scanning || restarted.last.Error != "" {
		t.Fatal("cancelled results survived restart")
	}
}

func TestFinishScanPublishesVerifiedRowsAcrossRestart(t *testing.T) {
	for _, mode := range []string{"fresh", "reused", "partial", "changed evidence"} {
		t.Run(mode, func(t *testing.T) {
			a, run, ctx := pendingScan(t)
			engineTime := a.dockerAt
			status := "fresh engine"
			if mode == "reused" {
				status = run.docker
			}
			var failure error
			if mode == "partial" {
				failure = errors.New("private fixture error")
			}
			if mode == "changed evidence" {
				changed := a.scanningItems["cache"]
				changed.Private = 2e6
				a.scanningItems["cache"] = changed
			}
			a.finishScan(ctx, run, status, mode == "reused", 1, failure)
			if a.cancel != nil || a.scanningItems != nil || (a.dockerAt == engineTime) != (mode == "reused") {
				t.Fatal("run or engine lifetime not finalized")
			}
			restarted := newApp(t.Context(), a.home, a.store)
			if !maps.Equal(restarted.items, a.items) {
				t.Fatal("published rows did not survive restart")
			}
			for _, view := range []*app{a, restarted} {
				last := view.last
				if last.Scanning || last.Schema != snapshotSchema || last.Finished < run.started.Unix() ||
					last.Reused != 1 || last.Docker != status || last.Duration <= 0 || len(view.items) != 2 {
					t.Fatal("inconsistent scan metadata")
				}
				if (last.Error != "") != (failure != nil) || strings.Contains(last.Error, "private") {
					t.Fatal("incorrect partial result warning")
				}
				if _, exists := view.items["gone"]; exists || view.items["added"].Profile != "safe" {
					t.Fatal("old or provisional rows survived completion")
				}
				row := view.items["cache"]
				if row.Size != run.previous["cache"].Size+4096 {
					t.Fatal("previous row replaced fresh measurement")
				}
				if mode != "changed evidence" {
					if row.AI != run.previous["cache"].AI || row.AICache != "fixture" || row.Provider != "minimax" {
						t.Fatal("lost reusable summary")
					}
				} else if row.AI != "" || row.AICache != "" || row.Provider != "" || row.Method != "" {
					t.Fatal("stale summary survived changed evidence")
				}
			}
		})
	}
}

func TestLoadStateReclassifiesLegacySnapshot(t *testing.T) {
	a := newApp(t.Context(), t.TempDir(), t.TempDir())
	old := snapshot{Schema: snapshotSchema - 1, Scanning: true, Analyzing: true, Finished: 101, Items: []advice.Item{
		{ID: "cache", Group: "cache", Inode: 1, Action: "trash", Size: 64, Private: 64, Risk: "low", Profile: "blocked", Active: "legacy process exclusion"},
		{ID: "tree", Group: "worktree", Branch: "test", Inode: 2, Risk: "keep", TreeCheck: "ignored", Reason: "已阻止整树移动"},
	}}
	if err := a.persist(snapshotFile, old); err != nil {
		t.Fatal(err)
	}
	restored := newApp(t.Context(), a.home, a.store)
	if restored.last.Scanning || restored.last.Analyzing || restored.last.Schema != old.Schema || restored.last.Finished != old.Finished {
		t.Fatal("legacy state must display without pretending it has already been rescanned")
	}
	if cache := restored.items["cache"]; cache.Active != "" || cache.Profile != "safe" {
		t.Fatal("legacy process restriction survived")
	}
	if tree := restored.items["tree"]; tree.Profile != "blocked" || strings.Contains(tree.Reason, "已阻止整树移动") || tree.Reason == "" {
		t.Fatal("legacy worktree guidance was not migrated")
	}
}

func TestLoadStateRejectsUntrustedSnapshotAsAUnit(t *testing.T) {
	a := newApp(t.Context(), t.TempDir(), t.TempDir())
	if err := a.persist(historyFile, []receipt{{ID: "retained", Permanent: true}}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []snapshot{
		{Schema: 1, Items: []advice.Item{{ID: "obsolete"}}},
		{Schema: snapshotSchema + 1, Items: []advice.Item{{ID: "future"}}},
		{Schema: snapshotSchema, Items: []advice.Item{{ID: "valid"}, {ID: "invalid", Action: "trash"}}},
		{Schema: snapshotSchema - 1, Items: []advice.Item{{ID: "valid"}, {ID: "invalid", Branch: "fixture"}}},
	} {
		if err := a.persist(snapshotFile, s); err != nil {
			t.Fatal(err)
		}
		restored := newApp(t.Context(), a.home, a.store)
		if restored.last.Schema != 0 || len(restored.items) != 0 || len(restored.last.Items) != 0 {
			t.Fatal("retained untrusted scan data")
		}
		if len(restored.history) != 1 || restored.history[0].ID != "retained" {
			t.Fatal("invalid scan erased history")
		}
	}
}
