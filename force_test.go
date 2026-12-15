//go:build darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"kuri/internal/advice"
	"kuri/internal/tempfiles"
)

// The only homes in these tests are t.TempDir fixtures. No real socket,
// account, user Git configuration, system Trash or external service is used.
func forceSelection(t *testing.T, a *app, items ...advice.Item) request {
	t.Helper()
	ids := make([]string, len(items))
	for n, i := range items {
		ids[n] = i.ID
	}
	plan, err := a.previewForce(t.Context(), request{IDs: ids})
	if err != nil || plan.Ticket == "" || len(plan.Skipped) != 0 || len(plan.Items) != len(ids) {
		t.Fatalf("unexpected force preview: %+v %v", plan, err)
	}
	return request{Name: "force-permanent", Confirm: plan.Ticket, IDs: ids}
}

func TestForceAPITicketScope(t *testing.T) {
	a, items := trashFixture(t)
	ids := []string{items[pnpmStore].ID, items[goCache].ID}
	for _, bad := range []any{
		request{}, request{IDs: []string{"unknown"}}, request{IDs: []string{ids[0], ids[0]}},
		request{IDs: ids, Path: items[pnpmStore].Path}, request{IDs: ids, ID: ids[0]}, request{IDs: ids, Name: "permanent"},
		request{IDs: ids, Confirm: "other-ticket"}, request{IDs: ids, Key: "not-used"},
		map[string]any{"ids": ids, "force": true},
	} {
		serveAPI(t, a, http.MethodPost, "force/plan", bad, http.StatusBadRequest)
	}
	var p forcePlan
	raw := serveAPI(t, a, http.MethodPost, "force/plan", request{IDs: ids}, http.StatusOK)
	if err := json.Unmarshal(raw, &p); err != nil || p.Ticket == "" || len(p.Items) != 2 || p.Items[0].ID != ids[0] || p.Items[1].ID != ids[1] || len(p.Skipped) != 0 {
		t.Fatalf("unexpected preview %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 4 || string(fields["autoItems"]) != "[]" {
		t.Fatal("unexpected force preview fields")
	}
	q := request{Name: "force-permanent", Confirm: p.Ticket, IDs: ids}
	for _, change := range []func(*request){
		func(r *request) { r.Name = "permanent" }, func(r *request) { r.Name = "" },
		func(r *request) { r.Confirm = "" }, func(r *request) { r.Confirm = "changed" },
		func(r *request) { r.IDs = r.IDs[:1] }, func(r *request) { r.IDs = []string{ids[1], ids[0]} },
		func(r *request) { r.IDs = []string{ids[0], ids[0]} }, func(r *request) { r.IDs = []string{ids[0], items[npmCache].ID} },
		func(r *request) { r.Path = items[pnpmStore].Path }, func(r *request) { r.ID = ids[0] },
		func(r *request) { r.Key = "not-used" }, func(r *request) { r.Provider = "minimax" },
	} {
		bad := q
		change(&bad)
		serveAPI(t, a, http.MethodPost, "force/delete", bad, http.StatusBadRequest)
	}
	serveAPI(t, a, http.MethodGet, "force/delete", nil, http.StatusNotFound)
	serveAPI(t, a, http.MethodPost, "auto/delete", q, http.StatusBadRequest)
	if a.busy || len(a.history) != 0 {
		t.Fatal("invalid request changed state")
	}
	assertPayload(t, items[pnpmStore].Path, pnpmStore)
	assertPayload(t, items[goCache].Path, goCache)
	// Run the success path directly so there is no asynchronous startup scan.
	f, err := os.Open(filepath.Join(items[pnpmStore].Path, "payload"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out, err := a.forceDelete(t.Context(), q)
	if err != nil || out.Moved != 2 || len(out.Failed) != 0 || a.busy || len(a.history) != 2 {
		t.Fatalf("result %+v %v", out, err)
	}
	serveAPI(t, a, http.MethodPost, "force/delete", q, http.StatusBadRequest)
	assertPayload(t, items[npmCache].Path, npmCache)
	for _, r := range a.history {
		if !r.Permanent || r.Destination != "" || a.restore(r.ID) == nil {
			t.Fatal("unexpected restore")
		}
		if _, err := os.Lstat(r.Path); !os.IsNotExist(err) {
			t.Fatal("selected path still present")
		}
	}
}

func TestForcePreviewChanges(t *testing.T) {
	a, items := trashFixture(t)
	item := items[pnpmStore]
	for _, mode := range []string{"superseded", "expired", "generation", "scanning", "busy", "identity"} {
		t.Run(mode, func(t *testing.T) {
			q := forceSelection(t, a, item)
			switch mode {
			case "superseded":
				forceSelection(t, a, items[goCache])
			case "expired":
				a.forcePlan.expires = time.Now().Add(-time.Second)
			case "generation":
				a.generation++
			case "scanning":
				a.last.Scanning = true
			case "busy":
				a.busy = true
			case "identity":
				changed := item
				changed.Inode++
				a.items[item.ID] = changed
			}
			if _, err := a.forceDelete(t.Context(), q); !errors.Is(err, staleForce) {
				t.Fatalf("unexpected stale selection result: %v", err)
			}
			a.items[item.ID] = item
			a.last.Scanning, a.busy = false, false
			assertPayload(t, item.Path, pnpmStore)
		})
	}
	q := forceSelection(t, a, item)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if out, err := a.forceDelete(ctx, q); err != nil || out.Moved != 0 || len(out.Failed) != 1 || a.busy {
		t.Fatalf("cancelled %+v %v", out, err)
	}
	assertPayload(t, item.Path, pnpmStore)
	if len(a.history) != 0 {
		t.Fatal("incorrect history after rejection")
	}
}

func TestForceChangedFileSkipped(t *testing.T) {
	a, items := trashFixture(t)
	q := forceSelection(t, a, items[goCache], items[npmCache])
	path := filepath.Join(items[goCache].Path, "new.go")
	if err := os.WriteFile(path, []byte("new source"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := a.forceDelete(t.Context(), q)
	if err != nil || out.Moved != 1 || len(out.Failed) != 1 || len(a.history) != 1 || a.history[0].Path != items[npmCache].Path {
		t.Fatalf("result %+v %v", out, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new source" {
		t.Fatal("lost changed contents")
	}
	assertPayload(t, items[goCache].Path, goCache)
}

// Build a real, dirty linked checkout with a second checkout of the same
// name. Check that selection is tied to Git registration and not a basename.
func TestForceDirtyCheckoutAndChild(t *testing.T) {
	a, tree := worktreeFixture(t)
	main := filepath.Join(a.home, "Code", "main")
	sibling := filepath.Join(a.home, ".codex", "worktrees", "other", filepath.Base(tree.Path))
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + a.home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "PATH=/usr/bin:/bin", "GIT_ALLOW_PROTOCOL="}
		result, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %s, %v", args, result, err)
		}
		return strings.TrimSpace(string(result))
	}
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(tree.Path, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "node_modules/\n")
	write("package.json", "{}")
	write("package-lock.json", "{}")
	git(tree.Path, "add", ".")
	git(tree.Path, "-c", "user.name=Fixture Author", "-c", "user.email=author@example.invalid", "commit", "-qm", "fixture only")
	git(main, "worktree", "add", "-q", "-b", "another", sibling, "feature")
	write("package.json", "changed")
	write("untracked.go", "uncommitted")
	write("node_modules/dep/index.js", "ignored")
	setThread(t, a.home, tree.Path, 1, time.Now().Unix())
	byPath := map[string]advice.Item{}
	if err := advice.Discover(t.Context(), a.home, func(i advice.Item) {
		i = annotate(i, time.Now())
		a.mu.Lock()
		byPath[i.Path] = i
		a.items[i.ID] = i
		a.mu.Unlock()
	}); err != nil {
		t.Fatal(err)
	}
	tree = byPath[tree.Path]
	child := byPath[filepath.Join(tree.Path, "node_modules")]
	other := byPath[sibling]
	if tree.ID == "" || child.ID == "" || other.ID == "" || other.Name != tree.Name || tree.Changed == 0 || tree.Untracked == 0 || tree.Profile != "blocked" || tree.Risk != "keep" {
		t.Fatalf("unexpected fixture: tree=%s profile=%s risk=%s changed=%d untracked=%d child=%s other=%s", tree.Name, tree.Profile, tree.Risk, tree.Changed, tree.Untracked, child.Name, other.Name)
	}
	if _, err := a.previewTree(t.Context(), tree.ID); err == nil {
		t.Fatal("dirty checkout eligible for ordinary removal")
	}
	git(main, "worktree", "lock", tree.Path)
	// Selecting the child alone can never authorize removal of the parent.
	onlyChild := forceSelection(t, a, child)
	onlyChild.IDs = []string{tree.ID}
	if _, err := a.forceDelete(t.Context(), onlyChild); !errors.Is(err, staleForce) {
		t.Fatal("child ticket authorized deletion of its parent")
	}
	both := request{IDs: []string{child.ID, tree.ID}}
	p, err := a.previewForce(t.Context(), both)
	if err != nil || len(p.Items) != 1 || p.Items[0].ID != tree.ID || len(p.Skipped) != 1 || p.Ticket == "" {
		t.Fatalf("unexpected parent selection: %+v %v", p, err)
	}
	if _, err := a.forceDelete(t.Context(), request{Name: "force-permanent", Confirm: p.Ticket, IDs: both.IDs}); !errors.Is(err, staleForce) {
		t.Fatal("accepted duplicate scope")
	}
	identity := git(main, "log", "-1", "--format=%H %an <%ae>", "feature")
	mainHEAD := git(main, "rev-parse", "HEAD")
	q := request{Name: "force-permanent", Confirm: p.Ticket, IDs: []string{tree.ID}}
	write("untracked.go", "changed after review")
	if out, err := a.forceDelete(t.Context(), q); err != nil || out.Moved != 0 || len(out.Failed) != 1 {
		t.Fatalf("changed checkout accepted: %+v %v", out, err)
	}
	q = forceSelection(t, a, tree)
	file, err := os.Open(filepath.Join(tree.Path, "untracked.go"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	out, err := a.forceDelete(t.Context(), q)
	if err != nil || out.Moved != 1 || len(out.Failed) != 0 || len(a.history) != 1 || !a.history[0].Permanent || !a.history[0].Worktree || a.history[0].Path != tree.Path {
		t.Fatalf("result: %+v %v", out, err)
	}
	if _, err := os.Lstat(tree.Path); !os.IsNotExist(err) {
		t.Fatal("selected checkout remains")
	}
	if got := git(main, "log", "-1", "--format=%H %an <%ae>", "feature"); got != identity || git(main, "rev-parse", "HEAD") != mainHEAD {
		t.Fatal("branch commit, author or main checkout changed")
	}
	registry := git(main, "worktree", "list", "--porcelain")
	if strings.Contains(registry, "worktree "+tree.Path+"\n") || !strings.Contains(registry, "worktree "+sibling+"\n") {
		t.Fatal("unexpected checkout registration")
	}
	for _, id := range []string{tree.ID, child.ID} {
		if _, ok := a.items[id]; ok {
			t.Error("removed directory remained in scan", id)
		}
	}
	if _, ok := a.items[other.ID]; !ok {
		t.Fatal("same-name sibling disappeared from scan")
	}
	reloaded := newApp(t.Context(), a.home, a.store)
	if len(reloaded.history) != 1 || reloaded.history[0].Path != tree.Path || !reloaded.history[0].Permanent {
		t.Fatal("missing permanent cleanup record")
	}
	if slices.ContainsFunc(reloaded.last.Items, func(i advice.Item) bool { return i.ID == tree.ID || i.ID == child.ID }) {
		t.Fatal("stale child persisted")
	}
}

func TestForceSkippedTargetIsNotExecutable(t *testing.T) {
	a, items := trashFixture(t)
	replaced := items[goCache]
	retained := replaced.Path + "-retained"
	if err := os.Rename(replaced.Path, retained); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(retained, replaced.Path); err != nil {
		t.Fatal(err)
	}
	p, err := a.previewForce(t.Context(), request{IDs: []string{replaced.ID}})
	if err != nil || p.Ticket != "" || len(p.Items) != 0 || len(p.Skipped) != 1 {
		t.Fatalf("unexpected preview %+v %v", p, err)
	}
	if _, err := a.forceDelete(t.Context(), request{Name: "force-permanent", IDs: []string{replaced.ID}}); !errors.Is(err, staleForce) {
		t.Fatal("accepted empty authorization")
	}
	p, err = a.previewForce(t.Context(), request{IDs: []string{replaced.ID, items[npmCache].ID}})
	if err != nil || p.Ticket == "" || len(p.Skipped) != 1 || len(p.Items) != 1 || p.Items[0].ID != items[npmCache].ID {
		t.Fatalf("unexpected partial preview %+v %v", p, err)
	}
	q := request{Name: "force-permanent", IDs: []string{replaced.ID}, Confirm: p.Ticket}
	if _, err := a.forceDelete(t.Context(), q); !errors.Is(err, staleForce) {
		t.Fatal("skipped path accepted")
	}
	q.IDs = []string{items[npmCache].ID}
	if out, err := a.forceDelete(t.Context(), q); err != nil || out.Moved != 1 || len(out.Failed) != 0 {
		t.Fatalf("confirmed subset %+v %v", out, err)
	}
	assertPayload(t, retained, goCache)
	if dest, err := os.Readlink(replaced.Path); err != nil || dest != retained {
		t.Fatal("skipped symlink was touched")
	}
}

func TestForceMixedTreeAndAuto(t *testing.T) {
	a, tree, tmp := autoMixedFixture(t)
	review, err := a.prepareReview(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	q := request{Confirm: review.Ticket, IDs: []string{tree.ID}}
	var kept []string
	var nested string
	for _, row := range review.Rows {
		switch row.Kind {
		case "cache", "temp":
			kept = append(kept, row.ID)
		case "artifact":
			nested = row.ID
		default:
			continue
		}
		q.AutoIDs = append(q.AutoIDs, row.ID)
	}
	if len(kept) != 2 || len(q.AutoIDs) != 4 {
		t.Fatal("missing ordinary targets")
	}
	slices.Reverse(q.AutoIDs)
	raw := serveAPI(t, a, http.MethodPost, "force/plan", q, http.StatusOK)
	var plan forcePlan
	if err := json.Unmarshal(raw, &plan); err != nil || plan.Ticket == "" || plan.Ticket == review.Ticket || len(plan.Items) != 1 || len(plan.AutoItems) != 2 || len(plan.Skipped) != 2 {
		t.Fatalf("mixed preview %+v: %v", plan, err)
	}
	confirm := request{Confirm: plan.Ticket, Name: "force-permanent", IDs: q.IDs}
	for i, r := range plan.AutoItems {
		if r.Force || r.ID != kept[i] || r.Kind == "artifact" || r.Purpose == "" {
			t.Fatalf("lost context or duplicated scope: %+v", r)
		}
		confirm.AutoIDs = append(confirm.AutoIDs, r.ID)
	}
	for _, ids := range [][]string{nil, {nested}, {kept[0]}, q.AutoIDs, {kept[1], kept[0]}, {kept[0], kept[0]}} {
		bad := confirm
		bad.AutoIDs = ids
		serveAPI(t, a, http.MethodPost, "force/delete", bad, http.StatusBadRequest)
	}
	if _, err := os.Stat(tree.Path); err != nil || len(a.history) != 0 {
		t.Fatal("unconfirmed changes")
	}
	out, err := a.forceDelete(t.Context(), confirm)
	if err != nil || out.Moved != 3 || len(out.Failed) != 0 || len(a.history) != 3 || a.busy {
		t.Fatalf("unexpected result: %+v %v", out, err)
	}
	want := map[string]bool{tree.Path: true, filepath.Join(tmp, "first-test.log"): true, filepath.Join(a.home, goCache): true}
	for _, r := range a.history {
		if !want[r.Path] || !r.Permanent || r.Worktree != (r.Path == tree.Path) {
			t.Fatalf("unexpected history: %+v", r)
		}
		if _, err := os.Lstat(r.Path); !os.IsNotExist(err) {
			t.Fatal("not deleted")
		}
		delete(want, r.Path)
	}
	for _, path := range []string{"Code/main/.git", pnpmStore + "/keep", "test-temp/ui-demo/shot.png"} {
		if _, err := os.Stat(filepath.Join(a.home, path)); err != nil {
			t.Fatal("unselected file lost", path)
		}
	}
	if _, err = a.forceDelete(t.Context(), confirm); !errors.Is(err, staleForce) {
		t.Fatal("mixed replay")
	}
	if _, err = a.selectAuto(request{Confirm: review.Ticket, Name: "permanent", IDs: kept}); !errors.Is(err, staleAuto) {
		t.Fatal("auto replay")
	}
}

func TestForceMixedTicketBoundaries(t *testing.T) {
	a, items := trashFixture(t)
	manual := items[pnpmStore]
	p := autoPreviewFixture(t, a)
	id := p.Items[0].ID
	base := request{IDs: []string{manual.ID}, Confirm: p.Ticket, AutoIDs: []string{id}}
	for _, mutate := range []func(*request){
		func(r *request) { r.IDs = nil }, func(r *request) { r.Confirm = "" }, func(r *request) { r.Confirm = "invalid" },
		func(r *request) { r.AutoIDs = nil }, func(r *request) { r.AutoIDs = []string{manual.ID} },
		func(r *request) { r.AutoIDs = []string{id, id} }, func(r *request) { r.AutoIDs = []string{"unissued"} },
	} {
		bad := base
		mutate(&bad)
		serveAPI(t, a, http.MethodPost, "force/plan", bad, http.StatusBadRequest)
	}
	direct := request{Confirm: p.Ticket, Name: "permanent", IDs: []string{id}, AutoIDs: []string{id}}
	serveAPI(t, a, http.MethodPost, "auto/delete", direct, http.StatusBadRequest)
	if _, err := a.selectAuto(direct); !errors.Is(err, staleAuto) {
		t.Fatal("unexpected mixed automatic request")
	}
	for _, mode := range []string{"new auto preview", "expired auto", "expired force", "changed ordinary", "changed manual", "generation", "all nested"} {
		t.Run(mode, func(t *testing.T) {
			p := autoPreviewFixture(t, a)
			row := p.Items[0]
			target := manual
			if mode == "all nested" {
				target = a.items[row.ItemID]
			}
			preview, err := a.previewForce(t.Context(), request{IDs: []string{target.ID}, AutoIDs: []string{row.ID}, Confirm: p.Ticket})
			if err != nil || preview.Ticket == "" || len(preview.Items) != 1 {
				t.Fatalf("preview: %+v %v", preview, err)
			}
			confirm := request{IDs: []string{target.ID}, Confirm: preview.Ticket, Name: "force-permanent"}
			if mode == "all nested" {
				if len(preview.AutoItems) != 0 || len(preview.Skipped) != 1 {
					t.Fatal("duplicate path not removed")
				}
			} else {
				confirm.AutoIDs = []string{row.ID}
			}
			switch mode {
			case "new auto preview", "all nested":
				autoPreviewFixture(t, a)
			case "expired auto":
				a.autoPlan.Expires = time.Now().Unix() - 1
			case "expired force":
				a.forcePlan.expires = time.Now().Add(-time.Second)
			case "changed ordinary", "changed manual":
				i := a.items[row.ItemID]
				if mode == "changed manual" {
					i = manual
				}
				t.Cleanup(func() { a.items[i.ID] = i })
				changed := i
				changed.Inode++
				a.items[changed.ID] = changed
			case "generation":
				a.generation++
			}
			if _, err := a.forceDelete(t.Context(), confirm); !errors.Is(err, staleForce) || len(a.history) != 0 || a.busy {
				t.Fatalf("stale selection: %v", err)
			}
			for _, name := range []string{goCache, npmCache, pnpmStore} {
				assertPayload(t, items[name].Path, name)
			}
		})
	}
}

func TestForceMixedRejectFallback(t *testing.T) {
	for _, mode := range []string{"before preview", "after preview", "ordinary changed"} {
		t.Run(mode, func(t *testing.T) {
			a, items := trashFixture(t)
			p := autoPreviewFixture(t, a)
			row := p.Items[0]
			manual := items[pnpmStore]
			req := request{IDs: []string{manual.ID}, Confirm: p.Ticket, AutoIDs: []string{row.ID}}
			if mode == "before preview" {
				if err := os.Rename(manual.Path, manual.Path+"-old"); err != nil {
					t.Fatal(err)
				}
			}
			fp, err := a.previewForce(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "before preview" {
				if fp.Ticket != "" || len(fp.AutoItems) != 0 || len(fp.Skipped) == 0 {
					t.Fatal("no manual targets yet automatic deletion offered")
				}
				assertPayload(t, row.Path, strings.TrimPrefix(row.Path, a.home+"/"))
				return
			}
			if fp.Ticket == "" || len(fp.AutoItems) != 1 {
				t.Fatal("no mixed permit")
			}
			changed := manual.Path
			if mode == "ordinary changed" {
				changed = row.Path
			}
			if err := os.WriteFile(filepath.Join(changed, "new.go"), []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			req.Confirm, req.Name = fp.Ticket, "force-permanent"
			out, err := a.forceDelete(t.Context(), req)
			want := 0
			if mode == "ordinary changed" {
				want = 1
			}
			if err != nil || out.Moved != want || len(a.history) != want || len(out.Failed) == 0 {
				t.Fatalf("changed target: %+v %v", out, err)
			}
			assertPayload(t, row.Path, strings.TrimPrefix(row.Path, a.home+"/"))
			if _, err := os.Stat(filepath.Join(changed, "new.go")); err != nil {
				t.Fatal("changed contents deleted")
			}
		})
	}
}

func TestForceMixedStop(t *testing.T) {
	a, tree, tmp := autoMixedFixture(t)
	p := autoPreviewFixture(t, a)
	for _, c := range p.Items {
		if c.Kind != "temp" {
			continue
		}
		q := request{IDs: []string{tree.ID}, AutoIDs: []string{c.ID}, Confirm: p.Ticket}
		fp, err := a.previewForce(t.Context(), q)
		if err != nil || len(fp.AutoItems) != 1 || fp.Ticket == "" {
			t.Fatal("missing mixed preview")
		}
		q.Name, q.Confirm = "force-permanent", fp.Ticket
		roots := a.tempRoots
		a.tempRoots = func() []tempfiles.Root {
			if _, err := a.artifactProgress(p.Ticket, true); err == nil {
				t.Fatal("old ticket used to stop mixed cleanup")
			}
			status, err := a.artifactProgress(fp.Ticket, true)
			if err != nil || !status.Stopping || status.Checked != 1 || status.Moved != 1 {
				t.Fatalf("incorrect mixed progress: %+v %v", status, err)
			}
			return roots()
		}
		result, err := a.forceDelete(t.Context(), q)
		if err != nil || result.Moved != 1 || len(result.Failed) != 1 || len(a.history) != 1 || !a.history[0].Worktree {
			t.Fatalf("unexpected mixed stop: %+v %v", result, err)
		}
		if _, err := os.Stat(filepath.Join(tmp, "first-test.log")); err != nil {
			t.Fatal("deletion continued after stop")
		}
		return
	}
	t.Fatal("missing temporary fixture")
}
