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

	"kuri/internal/advice"
)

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
	move := instance.move
	instance.move = func(src string) (string, error) {
		if src != items[goCache].Path {
			t.Fatal("changed cache reached move")
		}
		dest, err := move(src)
		if err == nil {
			err = os.WriteFile(filepath.Join(items[npmCache].Path, "new"), []byte("changed"), 0600)
		}
		return dest, err
	}
	res, err := instance.trash(t.Context(), trashRequest(items[goCache], items[npmCache]))
	if err != nil || res.Moved != 1 || len(res.Failed) != 1 || instance.busy {
		t.Fatalf("result %+v err=%v", res, err)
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
			request := trashRequest(item)
			want := 0
			if when == "before" {
				swap()
			} else {
				// Replace the next directory with identical-looking content after
				// the first move, once the complete selection has been accepted.
				request = trashRequest(items[npmCache], item)
				want = 1
				move := instance.move
				instance.move = func(src string) (string, error) {
					if src != items[npmCache].Path {
						t.Fatal("replaced entry reached move")
					}
					dest, err := move(src)
					swap()
					return dest, err
				}
			}
			out, err := instance.trash(t.Context(), request)
			if err != nil || out.Moved != want || len(out.Failed) != 1 {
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
	for _, change := range []string{"pinned", "recent", "switched", "cancelled"} {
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
			case "cancelled":
				cancel()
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
