package main

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func row(id string, n int64) item {
	return item{ID: id, Path: "/fixture/" + id, Group: "cache", Action: "trash", Risk: "low", Size: n, Private: n, Modified: 100}
}

func TestCommonDenominator(t *testing.T) {
	// A: shared but shrinking. B: newly recommended. C: protected in v2.
	// D: manual. E: inventory only in v1. F: entirely new. G: ID mismatch.
	old := snapshot{Items: []item{row("a", 110), row("b", 20), row("c", 40), row("d", 50), row("e", 10), row("g", 12)}}
	old.Items[1].Risk = "review"
	old.Items[3].Risk = "review"
	old.Items[4].Action = "reveal"
	now := snapshot{Items: append([]item(nil), old.Items...)}
	now.Items = append(now.Items, row("f", 66))
	for n := range now.Items {
		now.Items[n].Profile = "safe"
	}
	now.Items[0].Private = 80
	now.Items[0].Provider, now.Items[0].AI = "ark", "sample"
	now.Items[1].Profile = "deep"
	now.Items[1].Provider, now.Items[1].AI, now.Items[1].Method = "ark", "sample", "extractive"
	now.Items[2].Profile = "blocked"
	now.Items[2].Active = "private activity data"
	now.Items[2].Provider, now.Items[2].AI = "codex", "protected"
	now.Items[3].Profile = "manual"
	now.Items[3].Modified++
	now.Items[4].Action = "trash"
	now.Items[5].Path = "/fixture/moved"
	r, err := compare(old, now)
	if err != nil {
		t.Fatal(err)
	}
	if r.V1.Selectable.Bytes != 232 || r.V1.Low.Bytes != 162 || r.V1.Gap.Bytes != 70 {
		t.Fatalf("baseline %+v", r.V1)
	}
	if r.V2.Selectable.Bytes != 238 || r.V2.Safe.Bytes != 168 || r.V2.Deep.Bytes != 188 || r.V2.SafeGap.Bytes != 70 || r.V2.DeepGap.Bytes != 50 || r.V2.Blocked.Bytes != 40 {
		t.Fatalf("v2 %+v", r.V2)
	}
	c := r.Common
	if c.LowNowProtected != (amount{1, 40}) || r.Both.LowNowProtected.Count != 0 ||
		r.Coverage.DeepSummaries != 2 || r.Coverage.Extractive != 1 || r.Coverage.Generated != 2 {
		t.Fatalf("wrong protection or model split: %+v", r)
	}
	if c.SafeDelta != -40 || c.DeepDelta != -20 {
		t.Fatalf("wrong weighted deltas: %+v", c)
	}
	if c.Denominator != (amount{4, 190}) || c.V1.Low.Bytes != 120 || c.V2.Safe.Bytes != 80 || c.V2.Deep.Bytes != 100 || c.Changed != 2 {
		t.Fatalf("denominator %+v", c)
	}
	if r.Both.Denominator != (amount{3, 150}) || r.Both.V1.Low.Bytes != 80 || r.Unchanged.Denominator != (amount{2, 60}) {
		t.Fatalf("subsets %+v, %+v", r.Both, r.Unchanged)
	}
	if r.Added.Selectable != (amount{1, 66}) || r.NewlySelectable != (amount{1, 10}) || r.PathMismatch != 1 {
		t.Fatalf("new ID accounting %+v", r)
	}
}

func TestConservativeExclusions(t *testing.T) {
	s := snapshot{Items: []item{row("a", 10), row("A/inside", 3), row("abc", 8), row("dup", 4), row("dup", 5), row("unknown", 5), row("bad", 6), row("too-big", 7), row("empty", 0), row("tree", 9), row("parent", 5), row("parent/node_modules", 20)}}
	s.Items[5].Unknown = 1
	s.Items[6].Action = "delete"
	s.Items[7].Private = 8
	s.Items[9].Group = "worktree"
	s.Items[10].Action = "reveal"
	for i := range s.Items {
		s.Items[i].Profile = "safe"
	}
	r, err := compare(s, s)
	if err != nil {
		t.Fatal(err)
	}
	if r.V1.Low != (amount{2, 28}) || r.V2.Safe != r.V1.Low || r.V2.Deep != r.V1.Low || r.Common.Denominator != r.V1.Low {
		t.Fatalf("overlap or malformed entries counted: %+v", r)
	}
	if r.SkippedV2.Invalid != 5 || r.SkippedV2.Overlap != 2 || r.SkippedV2.Unmeasured != 2 {
		t.Fatalf("%+v", r.SkippedV2)
	}
	if _, err := compare(snapshot{Items: []item{row("a", math.MaxInt64), row("b", 1)}}, s); err == nil {
		t.Fatal("overflow accepted")
	}
}

func TestCoverage(t *testing.T) {
	s := snapshot{Items: []item{row("one", 30), row("two", 0), row("three", 0), row("four", 50), row("five", 1)}}
	for i, provider := range []string{"ark", "codex", "minimax", "local", "ark"} {
		v := &s.Items[i]
		v.Group, v.Profile, v.Risk, v.Action = "worktree", "manual", "review", "reveal"
		v.AI, v.Provider = "private summary", provider
	}
	s.Items[4].AI = "  "
	s.Items[0].Active = "private activity"
	s.Items[0].Untracked = 1
	s.Items[0].Purpose = "private purpose"
	s.Items[0].Context.Pinned = true
	s.Items[0].Context.Source = "Codex 标题归纳（已归档）"
	s.Items[0].Context.Threads = 4
	s.Items[2].Context.Commit = "private commit"
	s.Items[2].Risk = "keep"
	s.Items[3].Context.Source = "Codex 任务名归纳"
	s.Items[3].Context.Threads = 1
	s.Items[4].Context.Threads = 1
	r, err := compare(snapshot{Items: []item{}}, s)
	if err != nil {
		t.Fatal(err)
	}
	c := r.Coverage
	if c.TreePurposes != 1 || c.TreeUnknown != 3 || c.TreeSummaries != 1 {
		t.Fatalf("wrong worktree coverage %+v", c)
	}
	if c.Inventory != 5 || c.Items != 3 || c.Model != 1 || c.Rules != 2 || c.CodexTitles != 2 || c.CodexLinked != 3 || c.TreeTitles != 2 ||
		c.Protected != 2 || c.Active != 1 || c.Pinned != 1 || c.Changed != 1 || c.Worktrees != 4 || c.Markers != 1 {
		t.Fatalf("wrong coverage %+v", c)
	}
	if r.V2.Selectable.Count != 0 {
		t.Fatal("included worktrees in recommendations")
	}
}

func TestUnknownPurposeIsNotCoverage(t *testing.T) {
	for _, purpose := range []string{
		"", "  ", "用途待确认", "未能确认任务用途", "未能确认用途，建议核实。",
		"Codex 保留的空工作目录", "任务用途不明确", "用途未知",
	} {
		i := row("project", 100)
		i.Group, i.Action, i.Purpose = "worktree", "reveal", purpose
		i.Provider, i.AI, i.Context.Threads = "minimax", "sample", 1
		var c coverage
		c.record(i)
		if c.TreePurposes != 0 || c.TreeUnknown != 1 || c.TreeSummaries != 1 || c.CodexLinked != 1 {
			t.Fatalf("mistook unknown purpose for coverage: %+v", c)
		}
	}
	i := row("generic", 1)
	i.Purpose, i.Context.Purpose = "工作副本", "用途待确认"
	if i.knownPurpose() {
		t.Error("generic display text overrode unknown context")
	}
	i.Context.Purpose, i.Context.Source = "", "分离 HEAD，提交不能确定本目录用途"
	if i.knownPurpose() {
		t.Error("inconclusive source counted as a purpose")
	}
}

func TestProtectionUsesCommonWeight(t *testing.T) {
	old := snapshot{Items: []item{row("shrinking", 90), row("growing", 70), row("manual", 20)}}
	old.Items[2].Risk = "review"
	now := snapshot{Items: append([]item(nil), old.Items...)}
	now.Items[0].Profile, now.Items[0].Private = "blocked", 50
	now.Items[1].Profile, now.Items[1].Active = "safe", "busy"
	now.Items[1].Size, now.Items[1].Private = 120, 100
	now.Items[2].Profile = "blocked"
	r, err := compare(old, now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Common.Denominator != (amount{3, 140}) || r.Common.LowNowProtected != (amount{2, 120}) ||
		r.Common.V2.Blocked.Bytes != 140 || r.V2.Blocked.Bytes != 170 || r.Common.V1.Low.Bytes != 120 ||
		r.Both.Denominator.Count != 0 || r.V2.Selectable.Count != 0 {
		t.Fatalf("common and native protection counts were mixed: %+v", r)
	}
}

func TestCommandAndPrivacy(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	before := write("private-v1.json", `{"items":[{"id":"private-key","path":"/private-path","action":"trash","group":"cache","risk":"low","size":300,"private":200}]}`)
	after := write("private-v2.json", `{"error":"private error","items":[{"id":"private-key","path":"/private-path","action":"trash","group":"cache","risk":"low","profile":"safe","size":300,"private":275,"branch":"private-branch","ai":"private text","provider":"codex","purpose":"private purpose","context":{"threads":2,"source":"private source"}}]}`)
	for _, args := range [][]string{{before, after}, {"-json", before, after}} {
		var buf bytes.Buffer
		if err := run(args, &buf); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(buf.String(), "private") || strings.Contains(buf.String(), dir) {
			t.Fatal("sensitive value exposed")
		}
		if args[0] == "-json" {
			var r report
			if err := json.Unmarshal(buf.Bytes(), &r); err != nil || r.Common.Denominator.Bytes != 200 || r.Coverage.Services["codex"] != 1 || !r.SkippedV2.Warning {
				t.Fatal("bad JSON output")
			}
		} else if !strings.Contains(buf.String(), "共同可重建样本") {
			t.Fatal("missing summary")
		}
	}
	for _, body := range []string{`{"items":[]}{}`, `{"items":[],"scanning":true}`, `{}`, `{"items":null}`, `{"items":"private"}`} {
		var buf bytes.Buffer
		err := run([]string{before, write("private-bad.json", body)}, &buf)
		if err == nil || strings.Contains(err.Error(), "private") || buf.Len() != 0 {
			t.Fatal("invalid snapshot disclosed or accepted")
		}
	}
}
