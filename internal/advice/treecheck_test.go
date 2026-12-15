package advice

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTreeCheckMatchesLivePreview(t *testing.T) {
	for _, tc := range []struct {
		name, status, reason string
		ignored              int
	}{
		{"clean", "ready", "单独确认", 0},
		{"dependencies", "ready", "单独确认", 2},
		{"local content", "ignored", "无法确认可重建", 1},
		{"preview cap", "ignored", "超过预览上限", 21},
		{"hidden index", "blocked", "登记", 0},
		{"edited", "blocked", "未提交", 0},
		{"locked", "blocked", "锁定", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTreeFixture(t)
			switch tc.name {
			case "dependencies":
				file(t, filepath.Join(f.tree, "node_modules/component/index.js"), "example")
				file(t, filepath.Join(f.tree, ".DS_Store"), "test metadata")
			case "local content":
				file(t, filepath.Join(f.tree, "private/example.go"), "package local")
			case "preview cap":
				for n := range tc.ignored {
					file(t, filepath.Join(f.tree, fmt.Sprintf("scratch-%d.tmp", n)), "test")
				}
			case "hidden index":
				gitFixture(t, f.tree, "update-index", "--assume-unchanged", "package.json")
			case "edited":
				file(t, filepath.Join(f.tree, "package.json"), "changed")
			case "locked":
				gitFixture(t, f.main, "worktree", "lock", f.tree)
			}
			item := f.aged(t)
			if item.TreeCheck != tc.status || item.Ignored != tc.ignored || item.Action != "reveal" || !strings.Contains(item.Reason, tc.reason) {
				t.Fatalf("discovery got status=%q, count=%d, action=%q, reason=%q", item.TreeCheck, item.Ignored, item.Action, item.Reason)
			}
			if strings.Contains(item.Reason, "private") || strings.Contains(item.Reason, "scratch-") {
				t.Error("persisted reason exposed an ignored path")
			}
			review, err := InspectTree(t.Context(), f.home, item)
			if tc.status == "blocked" {
				if item.Risk != "keep" || err == nil {
					t.Fatal("blocked worktree can be moved")
				}
				return
			}
			if err != nil || item.Risk != "review" || review.Count != tc.ignored || review.Movable != (tc.status == "ready") {
				t.Fatalf("preview disagrees with discovery: %+v %v", review, err)
			}
		})
	}
}

func TestTreeCheckDoesNotAuthorizeMove(t *testing.T) {
	f := newTreeFixture(t)
	item := f.aged(t)
	review, err := InspectTree(t.Context(), f.home, item)
	if item.TreeCheck != "ready" || err != nil || !review.Movable {
		t.Fatalf("initial review: %+v %v", review, err)
	}
	// A lock lives in the common Git directory, leaving tree bytes and
	// mtimes untouched. The move must still perform a fresh registration check.
	gitFixture(t, f.main, "worktree", "lock", f.tree)
	if MoveTree(t.Context(), f.home, item, review, f.trash) == nil {
		t.Fatal("cached precheck allowed a locked tree to move")
	}
	if _, err := os.Lstat(f.tree); err != nil {
		t.Fatal(err)
	}
}
