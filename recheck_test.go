package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuri/internal/activity"
	"kuri/internal/advice"
)

// A pre-cancelled Load initializes the snapshot's private fields without
// inspecting a real process. Mark this empty fixture as a completed probe.
func idleUsage(ctx context.Context, home string) *activity.Snapshot {
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	s := activity.Load(stopped, home)
	s.Complete = true
	return s
}

func setThread(t *testing.T, home, root string, pinned int, last int64) {
	t.Helper()
	setThreadBranch(t, home, root, pinned, last, "")
}

func setThreadBranch(t *testing.T, home, root string, pinned int, last int64, branch string) {
	t.Helper()
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	sql := fmt.Sprintf("CREATE TABLE IF NOT EXISTS threads(cwd,updated_at,is_pinned,archived,git_branch); DELETE FROM threads; INSERT INTO threads VALUES('%s',%d,%d,0,'%s');", strings.ReplaceAll(root, "'", "''"), last, pinned, strings.ReplaceAll(branch, "'", "''"))
	cmd := exec.Command("/usr/bin/sqlite3", "-init", "/dev/null", filepath.Join(dir, "state_1.sqlite"), sql)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestTrashRejectsIncompleteProfiles(t *testing.T) {
	instance, items := trashFixture(t)
	for _, profile := range []string{"", "blocked", "unknown"} {
		item := items[goCache]
		item.Profile = profile
		instance.items[item.ID] = item
		if _, err := instance.trash(t.Context(), trashRequest(item)); err == nil {
			t.Fatalf("accepted profile %q", profile)
		}
		assertPayload(t, item.Path, goCache)
	}
}

func TestTrashChecksEveryMove(t *testing.T) {
	instance, items := trashFixture(t)
	count := 0
	instance.loadUsage = func(ctx context.Context, home string) *activity.Snapshot {
		count++
		if count == 1 {
			return idleUsage(ctx, home)
		}
		return &activity.Snapshot{}
	}
	res, err := instance.trash(t.Context(), trashRequest(items[goCache], items[npmCache]))
	if err != nil || count != 2 || res.Moved != 1 || len(res.Failed) != 1 || instance.busy {
		t.Fatalf("result %+v count=%d err=%v", res, count, err)
	}
	assertPayload(t, items[npmCache].Path, npmCache)
}

func TestTrashRejectsReplacedDirectory(t *testing.T) {
	for _, when := range []string{"before", "during"} {
		t.Run(when, func(t *testing.T) {
			instance, items := trashFixture(t)
			item := items[goCache]
			swap := func() {
				if err := os.Rename(item.Path, item.Path+"-previous"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(item.Path, 0700); err != nil {
					t.Fatal(err)
				}
				p := filepath.Join(item.Path, "payload")
				if err := os.WriteFile(p, []byte(goCache), 0600); err != nil {
					t.Fatal(err)
				}
				stamp := time.Unix(item.Modified, 0)
				for _, name := range []string{p, item.Path} {
					if err := os.Chtimes(name, stamp, stamp); err != nil {
						t.Fatal(err)
					}
				}
			}
			if when == "before" {
				swap()
			} else {
				instance.loadUsage = func(ctx context.Context, home string) *activity.Snapshot { swap(); return idleUsage(ctx, home) }
			}
			out, err := instance.trash(t.Context(), trashRequest(item))
			if err != nil || out.Moved != 0 || len(out.Failed) != 1 {
				t.Fatalf("replacement was not blocked: %+v %v", out, err)
			}
			assertPayload(t, item.Path, goCache)
		})
	}
}

func TestDependencyRechecksOwningCheckout(t *testing.T) {
	instance, _ := trashFixture(t)
	root := filepath.Join(instance.home, "Code", "project")
	deps := filepath.Join(root, "packages/ui/node_modules")
	for _, dir := range []string{deps, filepath.Join(root, ".git"), root + "-other"} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	item := advice.Item{Path: deps, Group: "deps", Profile: "manual", Risk: "review"}
	before := time.Now().Add(-8 * 24 * time.Hour).Unix()
	setThread(t, instance.home, root+"-other", 1, before)
	if err := instance.recheck(t.Context(), item); err != nil {
		t.Fatalf("sibling: %v", err)
	}
	setThreadBranch(t, instance.home, root, 1, before, "prior")
	if err := instance.recheck(t.Context(), item); err == nil || !strings.Contains(err.Error(), "其他分支") {
		t.Fatalf("another branch uses project dependencies: %v", err)
	}
	setThread(t, instance.home, root, 1, before)
	if err := instance.recheck(t.Context(), item); err == nil || !strings.Contains(err.Error(), "置顶") {
		t.Fatalf("pinned: %v", err)
	}
	setThread(t, instance.home, root, 0, time.Now().Add(-71*time.Hour).Unix())
	if err := instance.recheck(t.Context(), item); err == nil || !strings.Contains(err.Error(), "近三天") {
		t.Fatalf("recent: %v", err)
	}
	setThread(t, instance.home, root, 0, before)
	if err := instance.recheck(t.Context(), item); err != nil {
		t.Fatalf("idle: %v", err)
	}
	item.Context.Threads = 2
	if err := instance.recheck(t.Context(), item); err == nil {
		t.Fatal("thread count changed")
	}
	if err := os.WriteFile(filepath.Join(instance.home, ".codex/state_1.sqlite"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	item.Context.Threads = 0
	if err := instance.recheck(t.Context(), item); err == nil || !strings.Contains(err.Error(), "核实") {
		t.Fatalf("unreadable index: %v", err)
	}
}

func TestTreeRechecksAfterPreview(t *testing.T) {
	for _, change := range []string{"pinned", "recent", "switched", "process", "cancelled"} {
		t.Run(change, func(t *testing.T) {
			instance, item := worktreeFixture(t)
			permit, err := instance.previewTree(t.Context(), item.ID)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch change {
			case "pinned":
				setThread(t, instance.home, item.Path, 1, time.Now().Add(-8*24*time.Hour).Unix())
			case "recent":
				setThread(t, instance.home, item.Path, 0, time.Now().Unix())
			case "switched":
				setThreadBranch(t, instance.home, item.Path, 0, time.Now().Unix(), "previous")
			case "process":
				instance.loadUsage = func(context.Context, string) *activity.Snapshot { return nil }
			case "cancelled":
				instance.loadUsage = func(ctx context.Context, home string) *activity.Snapshot { cancel(); return idleUsage(ctx, home) }
			}
			input := request{ID: item.ID, Path: item.Path, Confirm: permit.Ticket}
			if err := instance.archiveTree(ctx, input); err == nil {
				t.Fatal("unexpected move")
			}
			if instance.busy || instance.pending != nil || len(instance.history) > 0 {
				t.Fatal("wrong state after failed recheck")
			}
			if _, err := os.Lstat(item.Path); err != nil {
				t.Fatal(err)
			}
			if change == "pinned" {
				if _, err := instance.previewTree(t.Context(), item.ID); err == nil {
					t.Fatal("preview accepted new pin")
				}
			}
		})
	}
}
