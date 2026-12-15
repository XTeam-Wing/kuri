package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuri/internal/activity"
	"kuri/internal/advice"
)

// All files, including the fake Trash destination, are in a disposable home.
func manualFixture(t *testing.T) (*app, advice.Item) {
	t.Helper()
	a, items := trashFixture(t)
	t.Setenv("HOME", a.home)
	i := items[pnpmStore]
	a.move = func(path string) (string, error) {
		if path != i.Path {
			t.Fatal("unexpected move target")
		}
		dest := filepath.Join(a.home, ".Trash", "temporary-test-store")
		return dest, os.Rename(path, dest)
	}
	return a, i
}

func manualRequest(p *manualPermit) request {
	return request{ID: p.ID, Confirm: p.Ticket, Name: p.Basename, Path: p.Path}
}

func TestManualMoveRestore(t *testing.T) {
	a, i := manualFixture(t)
	if _, err := a.trash(t.Context(), trashRequest(i)); err == nil {
		t.Fatal("manual entry movable via batch")
	}
	p, err := a.previewManual(t.Context(), i.ID)
	if err != nil || p.Size != i.Size || p.Files != i.Files || p.Ticket == "" || p.Basename != "store" ||
		p.Impact == "" || p.Warning == "" || p.Name != i.Name || p.ID != i.ID || p.Path != i.Path {
		t.Fatalf("bad permit %+v, %v", p, err)
	}
	var fields map[string]any
	raw, err := json.Marshal(p)
	if err != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 11 {
		t.Fatal("unexpected public permit fields")
	}
	for _, key := range []string{"ticket", "id", "name", "path", "basename", "size", "private", "modified", "files", "impact", "warning"} {
		if _, present := fields[key]; !present {
			t.Errorf("missing permit field %q", key)
		}
	}
	i.AI = "new display text"
	a.items[i.ID] = i
	input := manualRequest(p)
	if err := a.moveManual(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	if a.manual != nil || a.busy || len(a.history) != 1 || a.history[0].Worktree || a.history[0].Artifact || a.history[0].Temporary {
		t.Fatal("wrong history state or permit not consumed")
	}
	if err := a.moveManual(t.Context(), input); err == nil {
		t.Fatal("replayed permit")
	}
	reloaded := openTrashTestApp(t, a.home)
	if len(reloaded.history) != 1 || reloaded.history[0].Inode != i.Inode {
		t.Fatal("missing persistent restore record")
	}
	if err := reloaded.restore(a.history[0].ID); err != nil {
		t.Fatal(err)
	}
	assertPayload(t, i.Path, pnpmStore)
}

func TestManualTicketFields(t *testing.T) {
	a, i := manualFixture(t)
	for _, id := range []string{"", "not-issued"} {
		if _, err := a.previewManual(t.Context(), id); err == nil {
			t.Fatal("unknown ID accepted")
		}
	}
	p, err := a.previewManual(t.Context(), i.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*request){
		func(r *request) { r.ID = "bad" },
		func(r *request) { r.Path += "/other" },
		func(r *request) { r.Confirm = "trash" },
		func(r *request) { r.IDs = []string{i.ID} },
		func(r *request) { r.Name = "" },
		func(r *request) { r.Name = i.Name },
		func(r *request) { r.Name += " " },
	} {
		r := manualRequest(p)
		mutate(&r)
		if a.moveManual(t.Context(), r) == nil {
			t.Fatal("accepted forged request")
		}
	}
	a.manual.expires = time.Now().Add(-time.Second)
	if a.moveManual(t.Context(), manualRequest(p)) == nil {
		t.Fatal("expired permit accepted")
	}
	assertPayload(t, i.Path, pnpmStore)
}

func TestManualRevalidation(t *testing.T) {
	for _, mode := range []string{"directory", "during activity", "write during activity", "git", "unknown activity", "cancel", "generation", "active", "contents"} {
		t.Run(mode, func(t *testing.T) {
			a, i := manualFixture(t)
			a.move = func(string) (string, error) {
				t.Fatal("unsafe move attempted")
				return "", nil
			}
			p, err := a.previewManual(t.Context(), i.ID)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			swap := func() {
				if err := os.Rename(i.Path, i.Path+"-replaced"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(i.Path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "directory":
				swap()
			case "during activity":
				a.loadUsage = func(ctx context.Context, home string) *activity.Snapshot {
					swap()
					return idleUsage(ctx, home)
				}
			case "write during activity":
				a.loadUsage = func(ctx context.Context, home string) *activity.Snapshot {
					if err := os.WriteFile(filepath.Join(i.Path, "payload"), []byte(strings.Repeat("y", len(pnpmStore))), 0600); err != nil {
						t.Fatal(err)
					}
					return idleUsage(ctx, home)
				}
			case "git":
				if err := os.MkdirAll(filepath.Join(i.Path, "nested", ".git"), 0700); err != nil {
					t.Fatal(err)
				}
			case "unknown activity":
				a.loadUsage = func(context.Context, string) *activity.Snapshot { return &activity.Snapshot{} }
			case "cancel":
				cancel()
			case "generation":
				a.generation++
			case "active":
				i.Active = "仍在使用"
				a.items[i.ID] = i
				if _, err := a.previewManual(t.Context(), i.ID); err == nil || !strings.Contains(err.Error(), "退出") {
					t.Fatal("missing action guidance")
				}
			case "contents":
				if err := os.WriteFile(filepath.Join(i.Path, "payload"), []byte(strings.Repeat("x", len(pnpmStore))), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.moveManual(ctx, manualRequest(p)); err == nil || a.busy || len(a.history) > 0 {
				t.Fatal("change not detected")
			}
		})
	}
}

func TestManualModelWarningAndMoveFailure(t *testing.T) {
	a, _ := manualFixture(t)
	dir := filepath.Join(a.home, ".cache/modelscope/models")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "payload"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	var i advice.Item
	if err := advice.Discover(t.Context(), a.home, func(item advice.Item) {
		if item.Path == dir {
			i = item
		}
	}); err != nil {
		t.Fatal(err)
	}
	a.items[i.ID] = i
	p, err := a.previewManual(t.Context(), i.ID)
	if err != nil || !strings.Contains(p.Warning, "栗子复用本机 Qwen，移走可能使离线 AI 失效") {
		t.Fatalf("missing warning %+v, %v", p, err)
	}
	a.move = func(string) (string, error) { return "", errors.New("fixture failure") }
	if a.moveManual(t.Context(), manualRequest(p)) == nil || a.busy || len(a.history) != 0 || a.manual != nil {
		t.Fatal("move failure recorded as success")
	}
	assertPayload(t, dir, "fixture")
}

func TestManualSingleModel(t *testing.T) {
	a, _ := manualFixture(t)
	dir := filepath.Join(a.home, ".cache/modelscope/models")
	for _, name := range []string{"Qwen--Qwen2.5-0.5B-Instruct", "Example--Coder", "unrelated"} {
		snap := filepath.Join(dir, name, "snapshots", "master")
		if err := os.MkdirAll(snap, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(snap, "model.safetensors"), []byte("test only"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "Example--Coder"), filepath.Join(dir, "Alias--Coder")); err != nil {
		t.Fatal(err)
	}
	var root advice.Item
	if err := advice.Discover(t.Context(), a.home, func(i advice.Item) {
		if i.Path == dir {
			root = i
		}
	}); err != nil {
		t.Fatal(err)
	}
	a.items[root.ID] = root
	p, err := a.previewManual(t.Context(), root.ID)
	if err != nil || len(p.Models) != 2 {
		t.Fatalf("model catalog %v %v", p, err)
	}
	var child manualPermit
	var dependency string
	for _, m := range p.Models {
		if m.UsedByKuri {
			dependency = m.Path
			continue
		}
		child = m
	}
	if dependency != filepath.Join(dir, "Qwen--Qwen2.5-0.5B-Instruct") || child.Path != filepath.Join(dir, "Example--Coder") || child.Ticket == p.Ticket {
		t.Fatal("wrong models")
	}
	mixed := manualRequest(p)
	mixed.Path, mixed.Name = child.Path, child.Basename
	if a.moveManual(t.Context(), mixed) == nil {
		t.Fatal("parent ticket authorized child")
	}
	mixed = manualRequest(&child)
	mixed.Path, mixed.Name = p.Path, p.Basename
	if a.moveManual(t.Context(), mixed) == nil {
		t.Fatal("child ticket authorized parent")
	}
	a.move = func(path string) (string, error) {
		if path != child.Path {
			t.Fatal("unexpected move")
		}
		dest := filepath.Join(a.home, ".Trash", "child")
		return dest, os.Rename(path, dest)
	}
	if err := a.moveManual(t.Context(), manualRequest(&child)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dependency); err != nil {
		t.Fatal(err)
	}
	if len(a.history) != 1 || a.history[0].Inode != child.inode || a.history[0].Path != child.Path {
		t.Fatal("incorrect receipt")
	}
	if err := a.restore(a.history[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(child.Path); err != nil {
		t.Fatal(err)
	}
	if a.moveManual(t.Context(), manualRequest(p)) == nil {
		t.Fatal("unused parent ticket remained valid")
	}
}
