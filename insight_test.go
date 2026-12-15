package main

import (
	"kuri/internal/activity"
	"kuri/internal/advice"
	"kuri/internal/contextinfo"
	"strings"
	"testing"
	"time"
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
