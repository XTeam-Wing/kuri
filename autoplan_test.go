package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kuri/internal/activity"
	"kuri/internal/advice"
	"kuri/internal/tempfiles"
)

// Use real temporary files, a disposable Git worktree and a private fake Trash.
// Process probes and temporary roots are always injected by the fixture.
func autoMixedFixture(t *testing.T) (*app, advice.Item, string) {
	t.Helper()
	a, tree := artifactApp(t)
	tmp := filepath.Join(a.home, "test-temp")
	second := filepath.Join(a.home, "other-temp")
	a.tempRoots = func() []tempfiles.Root {
		return []tempfiles.Root{{Path: tmp, Label: "测试目录"}, {Path: second, Label: "另一目录"}}
	}
	a.tempUsage = func(ctx context.Context, h string, roots ...string) *activity.Snapshot { return idleUsage(ctx, h) }
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-5 * 24 * time.Hour)
	for _, rel := range []string{goCache + "/payload", pnpmStore + "/keep", "test-temp/first-test.log", "test-temp/session-notes/password.txt", "test-temp/ui-demo/shot.png"} {
		path := filepath.Join(a.home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("test fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	usage := idleUsage(t.Context(), a.home)
	if err := advice.Discover(t.Context(), a.home, func(i advice.Item) {
		if i.Path == filepath.Join(a.home, goCache) || i.Path == filepath.Join(a.home, pnpmStore) {
			a.mu.Lock()
			a.items[i.ID] = annotate(i, usage, time.Now())
			a.mu.Unlock()
		}
	}); err != nil {
		t.Fatal(err)
	}
	a.move = func(src string) (string, error) { t.Fatalf("unexpected Trash API %s", src); return "", nil }
	loadedGroups(t, a)
	t.Cleanup(func() { a.mu.Lock(); defer a.mu.Unlock(); a.resetOrganizer() })
	return a, tree, tmp
}

func autoPreviewFixture(t *testing.T, a *app) *autoPlan {
	t.Helper()
	p, err := a.previewAuto(t.Context())
	if err != nil || p.Ticket == "" || p.Expires <= time.Now().Unix() || p.sources != nil {
		t.Fatalf("preview %v %v", p, err)
	}
	return p
}

func TestAutoMixedSubsetPermanent(t *testing.T) {
	a, tree, tmp := autoMixedFixture(t)
	p := autoPreviewFixture(t, a)
	if len(p.Items) != 4 || p.Warning != "" {
		t.Fatalf("unexpected plan %+v", p)
	}
	q := request{Name: "permanent", Confirm: p.Ticket}
	for i, c := range p.Items {
		if c.Private <= 0 || c.ID == c.ItemID || len(c.ID) != 22 || c.Selected {
			t.Fatal("invalid candidate")
		}
		switch c.Kind {
		case "cache":
			if c.Path != filepath.Join(a.home, goCache) {
				t.Fatal("manual cache in automatic plan")
			}
		case "artifact":
			if c.ItemID != tree.ID || !strings.HasPrefix(c.Path, tree.Path+"/.local/") {
				t.Fatal("worktree root exposed")
			}
			if c.Name == "second.zip" {
				continue
			}
		case "temp":
			if c.Path != filepath.Join(tmp, "first-test.log") || a.organizer.groups[c.ItemID] == nil {
				t.Fatal("unsafe temp action")
			}
		default:
			t.Fatalf("unexpected kind %q", c.Kind)
		}
		q.IDs = append(q.IDs, c.ID)
		// Neither response decoration nor later model summaries change the
		// original server-side capability.
		p.Items[i].Path = tree.Path
		p.Items[i].Selected = true
	}
	updated := tree
	updated.AI = "新的摘要。"
	a.items[tree.ID] = updated
	out, err := a.moveAuto(t.Context(), q)
	if err != nil || out.Moved != 3 || len(out.Failed) != 0 || a.busy || len(a.history) != 3 {
		t.Fatalf("move %+v %v", out, err)
	}
	if _, err = a.moveAuto(t.Context(), q); !errors.Is(err, staleAuto) {
		t.Fatal("replayed mixed plan")
	}
	for _, path := range []string{tree.Path, filepath.Join(tree.Path, "edit.go"), filepath.Join(tree.Path, ".local/outputs/second.zip"), filepath.Join(tmp, "ui-demo/shot.png"), filepath.Join(a.home, pnpmStore, "keep")} {
		if _, err = os.Lstat(path); err != nil {
			t.Fatalf("lost unselected file %s: %v", path, err)
		}
	}
	reloaded := newApp(t.Context(), a.home, a.store)
	reloaded.tempRoots = a.tempRoots
	if len(reloaded.history) != 3 || len(reloaded.items) != 1 {
		t.Fatalf("snapshot not invalidated %d %d", len(reloaded.history), len(reloaded.items))
	}
	for _, r := range reloaded.history {
		if !r.Permanent || r.Destination != "" || r.Worktree || r.Temporary != (filepath.Dir(r.Path) == tmp) || r.Artifact == (r.Path == filepath.Join(a.home, goCache)) {
			t.Fatalf("bad record %+v", r)
		}
		if err = reloaded.restore(r.ID); err == nil {
			t.Fatal("permanent record must not be recoverable")
		}
		if _, err = os.Lstat(r.Path); !os.IsNotExist(err) {
			t.Fatal("deleted item still present")
		}
		if items, err := os.ReadDir(filepath.Join(a.home, ".Trash")); err != nil || len(items) > 0 {
			t.Fatal("permanent cleanup left a Trash item")
		}
	}
}

func TestAutoTicketsAndBlockedStates(t *testing.T) {
	a, items := trashFixture(t)
	a.move = func(string) (string, error) { t.Fatal("moved before validation"); return "", nil }
	first := autoPreviewFixture(t, a)
	if len(first.Items) != 2 || first.Warning == "" {
		t.Fatalf("expected normal review without temp inventory: %+v", first)
	}
	a.organizer = &organizer{state: organizeState{Scanning: true}, cancel: func() {}}
	p := autoPreviewFixture(t, a)
	if len(p.Items) != 2 || p.Warning == "" {
		t.Fatal("loading temp inventory prevented ordinary review")
	}
	id := p.Items[0].ID
	bad := []request{
		{Name: "permanent", Confirm: first.Ticket, IDs: []string{id}},
		{Name: "permanent", Confirm: p.Ticket, IDs: []string{first.Items[0].ID}},
		{Name: "permanent", Confirm: p.Ticket},
		{Name: "permanent", Confirm: p.Ticket, IDs: []string{id, id}},
		{Name: "permanent", Confirm: p.Ticket, IDs: []string{id, items[pnpmStore].ID}},
		{Name: "permanent", Confirm: p.Ticket, IDs: []string{id}, Path: p.Items[0].Path},
		{Confirm: p.Ticket, IDs: []string{id}},
		{Confirm: p.Ticket, IDs: []string{id}, Name: "Permanent"},
		{Confirm: p.Ticket, IDs: []string{id}, Name: "permanent "},
		{Confirm: p.Ticket, IDs: []string{id}, Name: p.Items[0].Name},
		{Name: "permanent", Confirm: p.Ticket, IDs: []string{id}, ID: p.Items[0].ItemID},
		{Name: "permanent", Confirm: p.Ticket, IDs: []string{id}, Key: "not-accepted"},
		{Name: "permanent", Confirm: p.Ticket, IDs: []string{id}, providerConfig: providerConfig{Provider: "custom"}},
	}
	for _, r := range bad {
		if _, err := a.moveAuto(t.Context(), r); !errors.Is(err, staleAuto) || a.busy {
			t.Fatalf("invalid request accepted: %+v", r)
		}
	}
	q := request{Name: "permanent", Confirm: p.Ticket, IDs: []string{id, p.Items[1].ID}}
	i := items[goCache]
	i.Active = "使用中"
	a.items[i.ID] = i
	if _, err := a.moveAuto(t.Context(), q); err == nil {
		t.Fatal("active entry accepted")
	}
	a.items[i.ID] = items[goCache]
	a.generation++
	if _, err := a.moveAuto(t.Context(), q); err == nil {
		t.Fatal("previous generation accepted")
	}
	p = autoPreviewFixture(t, a)
	a.autoPlan.Expires = time.Now().Unix() - 1
	if _, err := a.moveAuto(t.Context(), request{Name: "permanent", Confirm: p.Ticket, IDs: []string{p.Items[0].ID}}); err == nil {
		t.Fatal("expired ticket accepted")
	}
	for _, change := range []func(*advice.Item){
		func(x *advice.Item) { x.Profile = "manual" }, func(x *advice.Item) { x.ManualAllowed = true },
		func(x *advice.Item) { x.Private = 0 }, func(x *advice.Item) { x.Unknown = 1 },
		func(x *advice.Item) { x.Group = "worktree" }, func(x *advice.Item) { x.Action = "reveal" },
		func(x *advice.Item) { x.Risk = "keep" }, func(x *advice.Item) { x.Active = "active" },
	} {
		cache := items[goCache]
		change(&cache)
		if autoCache(cache) {
			t.Fatalf("included blocked target %+v", cache)
		}
	}
}

func TestAutoRecheckEachSource(t *testing.T) {
	a, tree, tmp := autoMixedFixture(t)
	p := autoPreviewFixture(t, a)
	q := request{Name: "permanent", Confirm: p.Ticket}
	for _, c := range p.Items {
		q.IDs = append(q.IDs, c.ID)
	}
	if err := os.Link(filepath.Join(tree.Path, ".local/logs/first.log"), filepath.Join(a.home, "another.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(a.home, goCache, "payload"), filepath.Join(a.home, "copy")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "first-test.log"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := a.moveAuto(t.Context(), q)
	if err != nil || out.Moved != 1 || len(out.Failed) != 3 || filepath.Base(a.history[0].Path) != "second.zip" {
		t.Fatalf("stale item moved %+v %v", out, err)
	}
}

func TestAutoStopAndActivity(t *testing.T) {
	a, _ := trashFixture(t)
	p := autoPreviewFixture(t, a)
	q := request{Name: "permanent", Confirm: p.Ticket, IDs: []string{p.Items[1].ID, p.Items[0].ID}}
	previous := a.loadUsage
	a.loadUsage = func(ctx context.Context, home string) *activity.Snapshot {
		if _, err := a.artifactProgress("other", true); err == nil {
			t.Fatal("foreign stop")
		}
		if progress, err := a.artifactProgress(q.Confirm, false); err != nil || progress.Moved == 0 {
			return previous(ctx, home)
		}
		if progress, err := a.artifactProgress(q.Confirm, true); err != nil || !progress.Stopping {
			t.Fatal("stop refused")
		}
		return previous(ctx, home)
	}
	out, err := a.moveAuto(t.Context(), q)
	if err != nil || out.Moved != 1 || len(out.Failed) != 1 || a.busy {
		t.Fatalf("stop %v %v", out, err)
	}
	if _, err := a.artifactProgress(q.Confirm, false); err == nil {
		t.Fatal("stale progress")
	}
	if _, err := os.Lstat(p.Items[0].Path); !os.IsNotExist(err) {
		t.Fatal("client reordered entries")
	}
	a.loadUsage = previous
	second := autoPreviewFixture(t, a)
	a.loadUsage = func(context.Context, string) *activity.Snapshot { return &activity.Snapshot{} }
	out, err = a.moveAuto(t.Context(), request{Name: "permanent", Confirm: second.Ticket, IDs: []string{second.Items[0].ID}})
	if err != nil || out.Moved != 0 || len(out.Failed) != 1 {
		t.Fatalf("incomplete usage %+v %v", out, err)
	}
}

func TestAutoNoDuplicateBytesAndRequestBound(t *testing.T) {
	var p autoPlan
	var sources []autoSource
	for i, path := range []string{"/fixture/big", "/fixture/big/child", "/fixture/big/CHILD", "/fixture/big2", "/fixture/link"} {
		ino := uint64(i + 1)
		if i == 4 {
			ino = 4
		}
		sources = append(sources, autoSource{item: &advice.Item{Path: path, Size: 100, Private: 100 - int64(i), Inode: ino}})
	}
	p.build(sources)
	if len(p.Items) != 2 || p.Omitted != 3 || p.Items[0].Path != "/fixture/big/child" || p.Items[1].Path != "/fixture/big2" {
		t.Fatalf("overlap %+v", p.Items)
	}
	sources = nil
	for i := range 1110 {
		sources = append(sources, autoSource{item: &advice.Item{Path: "/fixture"}, file: &advice.Artifact{Inode: uint64(i + 1), Size: 100, Private: 100, Relative: fmt.Sprintf(".local/out-%d.log", i)}})
	}
	p = autoPlan{}
	p.build(sources)
	q := request{Name: "permanent", Confirm: randomID()}
	for _, c := range p.Items {
		q.IDs = append(q.IDs, c.ID)
	}
	b, err := json.Marshal(q)
	if err != nil || len(b) > 32768 || len(q.IDs) != autoLimit || p.Omitted != 110 {
		t.Fatalf("invalid cap %d %d %v", len(b), len(q.IDs), err)
	}
}

func TestAutoPreviewSupersedesPendingAndRejectsStaleTemp(t *testing.T) {
	a, _ := testOrganize(t)
	loadedGroups(t, a)
	a.move = func(string) (string, error) { t.Fatal("unexpected stale temp move"); return "", nil }
	for _, change := range []string{"manual", "active", "refresh"} {
		p := autoPreviewFixture(t, a)
		if len(p.Items) != 2 {
			t.Fatalf("expected two old logs, got %+v", p.Items)
		}
		// Ordinary reads after ten minutes still use the inventory bound
		// to a live review; an explicit refresh must invalidate it.
		a.mu.Lock()
		a.organizer.state.Finished = time.Now().Add(-11 * time.Minute).Unix()
		a.mu.Unlock()
		if a.organize(false).Scanning {
			t.Fatal("periodic refresh replaced a live review")
		}
		c := p.Items[0]
		q := request{Name: "permanent", Confirm: p.Ticket, IDs: []string{c.ID}}
		if change == "refresh" {
			a.organize(true)
			loadedGroups(t, a)
		} else {
			e := *a.autoPlan.sources[c.ID].temp
			if change == "active" {
				e.Eligible = false
			} else {
				e.Manual = true
			}
			g := a.organizer.groups[c.ItemID]
			g.temp[e.ID] = e
		}
		if _, err := a.moveAuto(t.Context(), q); !errors.Is(err, staleAuto) {
			t.Fatalf("%s accepted", change)
		}
		if change != "refresh" {
			e := *a.autoPlan.sources[c.ID].temp
			a.organizer.groups[c.ItemID].temp[e.ID] = e
		}
	}
}

func TestAutoConcurrentPreviews(t *testing.T) {
	a, _ := trashFixture(t)
	entered, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	a.loadUsage = func(ctx context.Context, home string) *activity.Snapshot {
		wait := false
		once.Do(func() { close(entered); wait = true })
		if wait {
			<-proceed
		}
		return idleUsage(ctx, home)
	}
	done := make(chan error, 1)
	go func() { _, err := a.previewAuto(t.Context()); done <- err }()
	<-entered
	p, err := a.previewAuto(t.Context())
	close(proceed)
	earlier := <-done
	if err != nil || !errors.Is(earlier, staleAuto) || a.autoPlan.Ticket != p.Ticket {
		t.Fatalf("late preview replaced newer one: %v %v", earlier, err)
	}
}

func TestAutoReviewShowsActivitySinceScan(t *testing.T) {
	a, items := trashFixture(t)
	a.loadUsage = func(context.Context, string) *activity.Snapshot { return &activity.Snapshot{} }
	plan, err := a.prepareReview(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range plan.Rows {
		if r.ItemID == items[goCache].ID && r.Kind == "protected" && !r.Selected && strings.Contains(r.Reason, "占用") {
			return
		}
	}
	t.Fatal("missing reason for a new activity restriction")
}
