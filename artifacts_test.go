package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuri/internal/activity"
	"kuri/internal/advice"
)

func artifactApp(t *testing.T) (*app, advice.Item) {
	t.Helper()
	a, initial := worktreeFixture(t)
	write := func(rel, data string) {
		path := filepath.Join(initial.Path, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-96 * time.Hour)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "/.local/\n")
	write("edit.go", "uncommitted source")
	write(".local/logs/first.log", strings.Repeat("a", 2<<20))
	write(".local/outputs/second.zip", strings.Repeat("b", 1<<20))
	write(".local/outputs/secret.zip", strings.Repeat("x", 2<<20))
	write(".local/notes.md", "keep")
	var tree advice.Item
	if err := advice.Discover(t.Context(), a.home, func(item advice.Item) {
		if item.ID == initial.ID {
			tree = item
		}
	}); err != nil {
		t.Fatal(err)
	}
	tree = annotate(tree, idleUsage(t.Context(), a.home), time.Now())
	if tree.Profile != "blocked" || tree.TreeCheck != "blocked" || tree.Untracked == 0 || tree.ArtifactCount != 2 || tree.ArtifactBytes == 0 {
		t.Fatalf("invalid dirty tree %+v", tree)
	}
	a.items[tree.ID] = tree
	a.move = func(src string) (string, error) {
		if filepath.Ext(src) != ".log" && filepath.Base(src) != "second.zip" {
			t.Fatalf("refusing unexpected move %s", src)
		}
		dst := filepath.Join(a.home, ".Trash", filepath.Base(src))
		return dst, os.Rename(src, dst)
	}
	return a, tree
}

func artifactSelection(t *testing.T, a *app, tree advice.Item) (*artifactPlan, request) {
	t.Helper()
	p, err := a.previewArtifacts(t.Context(), tree.ID)
	if err != nil || len(p.Files) != 2 {
		t.Fatalf("preview %#v %v", p, err)
	}
	return p, request{ID: tree.ID, Path: tree.Path, Confirm: p.Ticket, IDs: []string{p.Files[0].ID}}
}

func TestMoveSelectedArtifactAndRestore(t *testing.T) {
	a, tree := artifactApp(t)
	p, req := artifactSelection(t, a, tree)
	if _, err := a.take(request{Confirm: "trash", IDs: []string{tree.ID}}); err == nil {
		t.Fatal("whole tree was selectable")
	}
	if _, err := a.previewTree(t.Context(), tree.ID); err == nil {
		t.Fatal("whole dirty tree was reviewable")
	}
	res, err := a.moveArtifacts(t.Context(), req)
	if err != nil || res.Moved != 1 || len(res.Failed) > 0 || a.busy {
		t.Fatalf("move %+v: %v", res, err)
	}
	if _, err = a.moveArtifacts(t.Context(), req); err == nil {
		t.Fatal("ticket replayed")
	}
	src := filepath.Join(tree.Path, p.Files[0].Relative)
	if _, err = os.Lstat(src); !os.IsNotExist(err) {
		t.Fatal("file not moved")
	}
	for _, rel := range []string{"edit.go", ".local/notes.md", ".local/outputs/secret.zip", ".git", p.Files[1].Relative} {
		if _, err = os.Lstat(filepath.Join(tree.Path, rel)); err != nil {
			t.Errorf("%s lost: %v", rel, err)
		}
	}
	reloaded := newApp(t.Context(), a.home, a.store)
	if len(reloaded.history) != 1 || !reloaded.history[0].Artifact {
		t.Fatal("missing artifact record")
	}
	record := reloaded.history[0]
	if err = os.WriteFile(src, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if reloaded.restore(record.ID) == nil {
		t.Fatal("overwrote a new file")
	}
	if err = os.Remove(src); err != nil {
		t.Fatal(err)
	}
	if err = reloaded.restore(record.ID); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(src); err != nil || len(data) != 2<<20 || data[0] != 'a' {
		t.Fatal("restore lost data")
	}
}

func TestArtifactTicketAndFileChange(t *testing.T) {
	a, tree := artifactApp(t)
	p, req := artifactSelection(t, a, tree)
	a.move = func(string) (string, error) { t.Fatal("unapproved move"); return "", nil }
	for _, invalid := range []func(*request){
		func(q *request) { q.IDs = nil },
		func(q *request) { q.IDs = []string{p.Files[0].ID, p.Files[0].ID} },
		func(q *request) { q.IDs = []string{p.Files[0].ID, tree.ID} },
		func(q *request) { q.Path = filepath.Join(tree.Path, ".local") },
		func(q *request) { q.ID = "unknown" },
		func(q *request) { q.Confirm = "trash" },
	} {
		wrong := req
		invalid(&wrong)
		if _, err := a.moveArtifacts(t.Context(), wrong); err == nil || a.busy {
			t.Fatal("accepted invalid selection")
		}
	}
	p.expires = time.Now().Add(-time.Second)
	if _, err := a.moveArtifacts(t.Context(), req); err == nil {
		t.Fatal("accepted stale ticket")
	}
	p, req = artifactSelection(t, a, tree)
	if err := os.WriteFile(filepath.Join(tree.Path, p.Files[0].Relative), []byte("updated after preview"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := a.moveArtifacts(t.Context(), req)
	if err != nil || r.Moved != 0 || len(r.Failed) != 1 {
		t.Fatalf("changed file %+v %v", r, err)
	}
}

func TestArtifactBatchRechecksActivity(t *testing.T) {
	a, tree := artifactApp(t)
	p, req := artifactSelection(t, a, tree)
	req.IDs = append(req.IDs, p.Files[1].ID)
	calls := 0
	a.loadUsage = func(ctx context.Context, home string) *activity.Snapshot {
		calls++
		if calls == 1 {
			return idleUsage(ctx, home)
		}
		return &activity.Snapshot{}
	}
	r, err := a.moveArtifacts(t.Context(), req)
	if err != nil || r.Moved != 1 || len(r.Failed) != 1 || len(a.history) != 1 {
		t.Fatalf("partial result %+v %v", r, err)
	}
	if _, err := os.Lstat(filepath.Join(tree.Path, p.Files[1].Relative)); err != nil {
		t.Fatal("second file lost")
	}
}

func TestArtifactStopIsScopedToActiveSelection(t *testing.T) {
	a, tree := artifactApp(t)
	p, req := artifactSelection(t, a, tree)
	req.IDs = append(req.IDs, p.Files[1].ID)
	move := a.move
	a.move = func(src string) (string, error) {
		if _, err := a.artifactProgress("wrong-ticket", true); err == nil {
			t.Fatal("invalid stop ticket")
		}
		status, err := a.artifactProgress(p.Ticket, true)
		if err != nil || !status.Stopping {
			t.Fatalf("stop: %v", err)
		}
		return move(src)
	}
	out, err := a.moveArtifacts(t.Context(), req)
	if err != nil || out.Moved != 1 || len(out.Failed) != 1 || len(a.history) != 1 || a.busy {
		t.Fatalf("result %+v %v", out, err)
	}
	if _, err := a.artifactProgress(p.Ticket, false); err == nil {
		t.Fatal("stale progress")
	}
	if _, err := os.Stat(filepath.Join(tree.Path, p.Files[1].Relative)); err != nil {
		t.Fatal("file after stop moved")
	}
}
