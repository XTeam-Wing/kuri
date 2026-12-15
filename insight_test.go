package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuri/internal/activity"
	"kuri/internal/advice"
	"kuri/internal/contextinfo"
)

func TestRecommendationBands(t *testing.T) {
	now := time.Now()
	item := advice.Item{Private: 2e9, Size: 3e9, Action: "trash", Group: "cache", Name: "Go 构建缓存", Risk: "review", Modified: now.Unix()}
	status := &activity.Snapshot{Complete: true}
	check := func(expected string) {
		t.Helper()
		if got := annotate(item, status, now); got.Profile != expected || got.Purpose == "" || got.Impact == "" {
			t.Fatalf("profile %q want %q", got.Profile, expected)
		}
	}
	check("deep")
	item.Risk = "low"
	check("safe")
	item.Unknown = 8
	check("manual")
	item.Unknown = 0
	item.Risk = "review"
	item.Group = "deps"
	check("manual")
	item.Modified = now.Add(-8 * 24 * time.Hour).Unix()
	check("deep")
	item.Context.Pinned = true
	check("blocked")
	item.Context = contextinfo.Context{LastActive: now.Unix()}
	check("blocked")
	item.Context = contextinfo.Context{}
	status.Complete = false
	check("blocked")
	status.Complete = true
	item.Group = "worktree"
	item.Action = "reveal"
	check("manual")
	item.Risk = "keep"
	check("blocked")
}

func TestTaskHintRetainedOnlyForUnchangedCheckout(t *testing.T) {
	old := advice.Item{Group: "worktree", ID: "one", Path: "/example", Branch: "feat/theme", Inode: 19, Context: contextinfo.Context{Purpose: "前端主题切换", Source: "Git 分支名推断", Commit: "abcd"}}
	next := old
	next.Context.Purpose = "界面"
	next.Context.Source = "Git 最近提交参考"
	next.Risk = "keep"
	got := next
	retainSpecificHint(&got, old)
	if got.Context.Purpose != old.Context.Purpose || got.Risk != "keep" {
		t.Fatal("hint not reused or decision changed")
	}
	for _, change := range []func(*advice.Item){
		func(i *advice.Item) { i.Context.Commit = "efgh" },
		func(i *advice.Item) { i.Context.LastActive = 3 },
		func(i *advice.Item) { i.Inode++ },
		func(i *advice.Item) { i.Context.Source = "Codex 任务名归纳" },
	} {
		got = next
		change(&got)
		retainSpecificHint(&got, old)
		if got.Context.Purpose != next.Context.Purpose {
			t.Fatal("stale task attribution")
		}
	}
}
func TestBriefAndModelBoundary(t *testing.T) {
	item := advice.Item{Name: "sensitive-name", Group: "worktree", Context: contextinfo.Context{Purpose: "未能确认任务用途"}, Branch: "private-branch", Path: "/private/repo", Risk: "keep", Action: "reveal"}
	item = annotate(item, nil, time.Now())
	brief := modelBrief(item)
	for _, forbidden := range []string{item.Name, item.Path, item.Branch} {
		if strings.Contains(brief, forbidden) {
			t.Fatalf("unexpected identifier in %s", brief)
		}
	}
	for _, bad := range []string{"已确认可以删除。", "未能确认用途，建议删除。", "未能确认用途 <script>。", "未能确认任务用途，直接删。"} {
		if acceptSentence(bad, item) {
			t.Errorf("accepted %s", bad)
		}
	}
	if !acceptSentence("未能确认任务用途，尚未确认空闲，移动可能影响当前工作。", item) {
		t.Fatal("valid neutral summary rejected")
	}
}

func TestCrossBranchProtectionInRecommendations(t *testing.T) {
	instance, _ := trashFixture(t)
	root := filepath.Join(instance.home, "project")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	setThreadBranch(t, instance.home, root, 1, now.Add(-8*24*time.Hour).Unix(), "previous")
	task := contextinfo.Load(t.Context(), instance.home).Lookup(t.Context(), root, "feature/docs-preview")
	for _, item := range []advice.Item{
		{Group: "worktree", Path: root, Action: "reveal", Risk: "review", Branch: "feature/docs-preview", Context: task},
		{Group: "deps", Path: filepath.Join(root, "node_modules"), Action: "trash", Risk: "review", Context: task},
	} {
		got := annotate(item, idleUsage(t.Context(), instance.home), now)
		if got.Profile != "blocked" || !strings.Contains(got.Active, "其他分支") || !strings.Contains(got.Active, "置顶") || !strings.Contains(got.Purpose, "文档预览") {
			t.Fatalf("incorrect recommendation %+v", got)
		}
	}
}
