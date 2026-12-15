package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuri/internal/advice"
	"kuri/internal/tempfiles"
)

func testOrganize(t *testing.T) (*app, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(t.Context(), home, filepath.Join(home, "store"))
	base := filepath.Join(home, "test-temp")
	for _, p := range []string{a.store, filepath.Join(home, ".Trash"), base, filepath.Join(home, "sandbox")} {
		if err = os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	a.tempRoots = func() []tempfiles.Root {
		return []tempfiles.Root{{Path: base, Label: "测试目录"}, {Path: filepath.Join(home, "sandbox"), Label: "另一目录"}}
	}
	a.move = func(p string) (string, error) {
		if filepath.Dir(p) != base {
			t.Fatal("unexpected path")
		}
		dst := filepath.Join(home, ".Trash", filepath.Base(p))
		return dst, os.Rename(p, dst)
	}
	old := time.Now().Add(-5 * 24 * time.Hour)
	for _, name := range []string{"test1.log", "test2.log", "ui-demo/shot.png", "ui-demo/page.html", "ui-demo/notes.py", "credential-sample/password.txt"} {
		p := filepath.Join(base, name)
		if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(p, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { a.mu.Lock(); defer a.mu.Unlock(); a.resetOrganizer() })
	return a, base
}

func loadedGroups(t *testing.T, a *app) organizeState {
	t.Helper()
	for range 500 {
		view := a.organize(false)
		if !view.Scanning {
			if view.Error != "" {
				t.Fatal(view.Error)
			}
			for _, g := range view.Groups {
				if g.Eligible+g.Protected+g.Manual != g.Count || g.Active > g.Protected {
					t.Fatal("overlapping statuses")
				}
			}
			return view
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("scan did not finish")
	return organizeState{}
}

func tempSelection(t *testing.T, a *app, name string) (member, request) {
	t.Helper()
	for _, g := range loadedGroups(t, a).Groups {
		list, err := a.openGroup(g.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range list.Items {
			if item.Name == name {
				return item, request{ID: g.ID, Confirm: list.Ticket, IDs: []string{item.ID}}
			}
		}
	}
	t.Fatalf("missing %s", name)
	return member{}, request{}
}

func TestOrganizeSeparateConsentAndRestore(t *testing.T) {
	a, base := testOrganize(t)
	secret, blocked := tempSelection(t, a, "credential-sample")
	if secret.Eligible || secret.Manual {
		t.Fatal("protected data selectable")
	}
	if _, err := a.previewTemp(t.Context(), blocked); err == nil {
		t.Fatal("issued unsafe ticket")
	}
	item, q := tempSelection(t, a, "ui-demo")
	if item.Eligible || !item.Manual || item.Private <= 0 {
		t.Fatalf("manual %+v", item)
	}
	if _, err := a.moveTemp(t.Context(), q, false); err == nil {
		t.Fatal("bulk accepted manual")
	}
	p, err := a.previewTemp(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	q.Path, q.Name = p.Path, p.Basename
	if _, err = a.moveTemp(t.Context(), q, true); err == nil {
		t.Fatal("ordinary ticket used as manual")
	}
	q.Confirm = p.Ticket
	q.Name += " "
	if _, err = a.moveTemp(t.Context(), q, true); err == nil {
		t.Fatal("imprecise name accepted")
	}
	q.Name = p.Basename
	r, err := a.moveTemp(t.Context(), q, true)
	if err != nil || r.Moved != 1 || len(r.Failed) > 0 || len(a.history) != 1 || !a.history[0].Temporary {
		t.Fatalf("move %+v %v", r, err)
	}
	if _, err = a.moveTemp(t.Context(), q, true); err == nil {
		t.Fatal("replay accepted")
	}
	loadedGroups(t, a)
	if err = a.restore(a.history[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(base, "ui-demo", "notes.py")); err != nil {
		t.Fatal("failed to restore directory")
	}
}

func TestTempChangesAndSelection(t *testing.T) {
	a, base := testOrganize(t)
	m, q := tempSelection(t, a, "test1.log")
	if !m.Eligible || m.Manual {
		t.Fatalf("expected eligible old log: %+v", m)
	}
	for _, bad := range []request{{ID: q.ID, IDs: []string{m.ID, m.ID}, Confirm: q.Confirm}, {ID: q.ID, IDs: q.IDs, Path: "/tmp", Confirm: q.Confirm}, {ID: q.ID, IDs: q.IDs, Confirm: "bad"}, {ID: q.ID, IDs: []string{"unknown"}, Confirm: q.Confirm}} {
		if _, err := a.moveTemp(t.Context(), bad, false); err == nil {
			t.Fatal("accepted malformed selection")
		}
	}
	if err := os.WriteFile(filepath.Join(base, m.Name), []byte("new data"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := a.moveTemp(t.Context(), q, false)
	if err != nil || out.Moved != 0 || len(out.Failed) != 1 {
		t.Fatalf("changed file %+v %v", out, err)
	}
	_, q = tempSelection(t, a, "test2.log")
	out, err = a.moveTemp(t.Context(), q, false)
	if err != nil || out.Moved != 1 || len(a.history) != 1 {
		t.Fatalf("move %+v %v", out, err)
	}
	loadedGroups(t, a)
	if err = a.restore(a.history[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(base, "test2.log")); err != nil {
		t.Fatal("did not restore ordinary file")
	}
}

func TestTempOpenFileDoesNotBlockConfirmedMove(t *testing.T) {
	a, base := testOrganize(t)
	path := filepath.Join(base, "test2.log")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	item, q := tempSelection(t, a, "test2.log")
	if !item.Eligible || item.Active {
		t.Fatalf("open descriptor changed eligibility: %+v", item)
	}
	if r, err := a.moveTemp(t.Context(), q, false); err != nil || r.Moved != 1 || len(r.Failed) != 0 {
		t.Fatalf("open file: %+v %v", r, err)
	}
	loadedGroups(t, a)
	if err := a.restore(a.history[0].ID); err != nil {
		t.Fatal(err)
	}
	original, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := os.Stat(path)
	if err != nil || !os.SameFile(original, restored) {
		t.Fatal("did not restore original file")
	}
}

func TestOrganizeCacheOutlivesMoveTicket(t *testing.T) {
	a, _ := testOrganize(t)
	item, q := tempSelection(t, a, "test2.log")
	a.mu.Lock()
	old := time.Now().Add(-time.Hour)
	a.organizer.state.Finished = old.Unix()
	a.organizer.groups[q.ID].expires = old
	a.mu.Unlock()
	if view := a.organize(false); view.Scanning || view.Finished != old.Unix() {
		t.Fatal("reading a tab restarted the inventory")
	}
	if _, err := a.selectTemp(q, false); err == nil {
		t.Fatal("expired ticket accepted")
	}
	again, next := tempSelection(t, a, "test2.log")
	if next.ID != q.ID || again.ID != item.ID || next.Confirm == "" || next.Confirm == q.Confirm {
		t.Fatal("reopening a cached group should renew only its ticket")
	}
	a.organize(true)
	loadedGroups(t, a)
	if _, err := a.openGroup(q.ID); err == nil {
		t.Fatal("refreshed inventory accepted an old group")
	}
}

func TestOrganizeRetainsWorktreeSessionProtection(t *testing.T) {
	const note = "工作树有关联的置顶会话。"
	root := "/Users/example/project"
	tree := advice.WorkspaceEntry{Path: root + "-feature", Primary: root, Type: "关联工作树", Registered: true, ID: "worktree"}
	item := advice.Item{ID: tree.ID, Group: "worktree", Path: tree.Path, TreeCheck: "ready", Risk: "review", Profile: "manual", Active: note}
	groups := map[string]*organization{}
	codeGroups(groups, []advice.WorkspaceEntry{tree}, []advice.Item{item})
	if len(groups) != 1 {
		t.Fatal("missing worktree group")
	}
	for _, group := range groups {
		if group.Active != 1 || group.Eligible > 0 || group.Protected != 1 || !strings.Contains(group.members[0].Reason, note) {
			t.Fatal("worktree session protection lost")
		}
	}
}

func TestProjectGroupingAndAIPrivacy(t *testing.T) {
	const marker = "private-fixture-branch"
	root := "/Users/example/Projects/" + marker
	project := advice.WorkspaceEntry{Path: root, Main: true, Project: marker, Primary: root, Type: "主仓库"}
	sibling := advice.WorkspaceEntry{Path: root + "-extra", Project: marker, Primary: root, Type: "关联工作树", Linked: true, Registered: true, Branch: marker, Head: "0123456789", ID: "item", Private: 500, Size: 1000}
	other := advice.WorkspaceEntry{Path: root + "-fake", Type: "普通目录"}
	i := advice.Item{Path: sibling.Path, ID: "item", Group: "worktree", TreeCheck: "ready", Risk: "review", Action: "reveal", Profile: "manual"}
	groups := map[string]*organization{}
	codeGroups(groups, []advice.WorkspaceEntry{project, sibling, other}, []advice.Item{i})
	if len(groups) != 2 {
		t.Fatalf("invalid grouping %d", len(groups))
	}
	for _, g := range groups {
		g.ID = randomID()
		g.Hint = g.insight(time.Now().Unix())
		data, _ := json.Marshal(groupSignal(g.groupSummary))
		if strings.Contains(string(data), marker) || strings.Contains(string(data), sibling.Head) || strings.Contains(string(data), "/Users/") {
			t.Fatal("identity reached model")
		}
		if g.Title == marker && (g.Count != 2 || g.Eligible != 1 || g.Private != 500 || !strings.Contains(g.Reason, "1 棵附加工作树")) {
			t.Fatalf("wrong group %+v", g)
		}
	}
}
