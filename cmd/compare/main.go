// Command compare measures Kuri's recommendations from two completed local
// snapshots. It never follows any path mentioned inside a snapshot.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type item struct {
	ID, Path, Group, Action, Risk, Profile  string
	Active, AI, Provider, Purpose, Branch   string
	Method                                  string
	Size, Private, Unknown, Modified, Files int64
	Changed, Untracked                      int
	Context                                 struct {
		Threads                 int
		Source, Commit, Purpose string
		Pinned                  bool
	}
}

type snapshot struct {
	Items     []item
	Scanning  bool
	Analyzing bool
	Error     string
}

// Output types contain no free text from the input, even on the JSON path.
type amount struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

func (a *amount) add(n int64) { a.Count++; a.Bytes += n }

type baseline struct {
	Selectable amount `json:"selectable"`
	Low        amount `json:"low"`
	Gap        amount `json:"gap"`
}

type current struct {
	Selectable amount `json:"selectable"`
	Safe       amount `json:"safe"`
	Deep       amount `json:"deepIncludingSafe"`
	DeepOnly   amount `json:"deepOnly"`
	SafeGap    amount `json:"safeGap"`
	DeepGap    amount `json:"deepGap"`
	Blocked    amount `json:"blocked"`
}

type comparison struct {
	Denominator     amount   `json:"denominator"`
	V1              baseline `json:"v1"`
	V2              current  `json:"v2"`
	LowNowProtected amount   `json:"lowNowProtected"`
	Changed         int      `json:"changedMetadata"`
	SafeDelta       int64    `json:"safeMinusLowBytes"`
	DeepDelta       int64    `json:"deepMinusLowBytes"`
}

type coverage struct {
	Analyzing     bool           `json:"analyzing"`
	Inventory     int            `json:"inventoryItems"`
	Items         int            `json:"items"`
	Model         int            `json:"modelSummaries"`
	Generated     int            `json:"generated"`
	Extractive    int            `json:"extractive"`
	DeepSummaries int            `json:"deepWithModelSummaries"`
	Rules         int            `json:"localRules"`
	Services      map[string]int `json:"services"`
	CodexLinked   int            `json:"codexLinkedItems"`
	CodexTitles   int            `json:"codexTitleItems"`
	Worktrees     int            `json:"worktrees"`
	Markers       int            `json:"emptyWorktreeMarkers"`
	Protected     int            `json:"protectedWorktrees"`
	Active        int            `json:"activeWorktrees"`
	Changed       int            `json:"dirtyWorktrees"`
	Pinned        int            `json:"pinnedWorktrees"`
	TreeTitles    int            `json:"worktreesWithCodexTitles"`
	TreeSummaries int            `json:"worktreesWithModelSummaries"`
	TreePurposes  int            `json:"worktreesWithPurpose"`
	TreeUnknown   int            `json:"worktreesWithoutPurpose"`
}

type exclusions struct {
	Invalid    int  `json:"invalidOrDuplicate"`
	Unmeasured int  `json:"unknownOrZeroPrivate"`
	Overlap    int  `json:"overlapping"`
	Warning    bool `json:"scanWarning"`
}

type report struct {
	V1              baseline   `json:"v1"`
	V2              current    `json:"v2"`
	Common          comparison `json:"commonRebuildable"`
	Both            comparison `json:"bothSelectable"`
	Unchanged       comparison `json:"unchangedMetadata"`
	Added           current    `json:"newIDs"`
	NewlySelectable amount     `json:"existingIDsNowSelectable"`
	PathMismatch    int        `json:"mismatchedIDs"`
	Coverage        coverage   `json:"coverage"`
	SkippedV1       exclusions `json:"v1Excluded"`
	SkippedV2       exclusions `json:"v2Excluded"`
}

func (i item) hasSummary() bool {
	switch i.Provider {
	case "minimax", "minimax-intl", "ark", "codex", "openai", "deepseek", "custom", "anthropic", "dashscope":
		return i.Size > 0 && strings.TrimSpace(i.AI) != ""
	}
	return false
}

// A fallback sentence explains uncertainty but is not a task description.
// A valid model summary or a linked Codex thread alone is not evidence of
// a known purpose. Prefer an explicit unknown hint over generic display text.
func (i item) knownPurpose() bool {
	if strings.TrimSpace(i.Purpose) == "" && strings.TrimSpace(i.Context.Purpose) == "" {
		return false
	}
	for _, field := range []string{i.Purpose, i.Context.Purpose, i.Context.Source} {
		for _, marker := range []string{
			"未能确认", "用途待确认", "用途待核实", "用途未确认", "未确认用途",
			"用途未知", "用途不明", "不能确定本目录用途", "未找到可核实的任务信息",
			"空工作目录", "空目录标记",
		} {
			if strings.Contains(field, marker) {
				return false
			}
		}
	}
	return true
}

func (c *coverage) record(i item) {
	c.Inventory++
	// The app excludes zero-size placeholders from its summary denominator.
	if i.Size > 0 {
		c.Items++
	}
	model := i.hasSummary()
	if model {
		c.Model++
		if i.Method == "extractive" {
			c.Extractive++
		} else {
			c.Generated++
		}
		if c.Services == nil {
			c.Services = map[string]int{}
		}
		c.Services[i.Provider]++
	}
	c.Rules = c.Items - c.Model
	if i.Context.Threads > 0 {
		c.CodexLinked++
	}
	title := strings.HasPrefix(i.Context.Source, "Codex 标题归纳") || strings.HasPrefix(i.Context.Source, "Codex 任务名归纳")
	if title {
		c.CodexTitles++
	}
	if i.Group != "worktree" {
		return
	}
	if i.Size == 0 && i.Branch == "" && i.Context.Commit == "" {
		c.Markers++
		return
	}
	c.Worktrees++
	if model {
		c.TreeSummaries++
	}
	if i.knownPurpose() {
		c.TreePurposes++
	} else {
		c.TreeUnknown++
	}
	if title {
		c.TreeTitles++
	}
	if i.Active != "" {
		c.Active++
	}
	dirty := i.Changed > 0 || i.Untracked > 0
	if dirty {
		c.Changed++
	}
	if i.Context.Pinned {
		c.Pinned++
	}
	if dirty || i.Context.Pinned || i.Active != "" || i.Profile == "blocked" || i.Risk == "keep" {
		c.Protected++
	}
}

type index struct {
	all     map[string]string
	pool    map[string]item
	stats   coverage
	skipped exclusions
}

var badSnapshot = errors.New("请提供两份已完成且格式正确的本地扫描快照")

func build(s snapshot, v2 bool) (index, error) {
	idx := index{all: make(map[string]string), pool: make(map[string]item)}
	if s.Items == nil || s.Scanning {
		return idx, badSnapshot
	}
	idx.skipped.Warning = s.Error != ""
	idx.stats.Analyzing = s.Analyzing
	for _, i := range s.Items {
		if _, ok := idx.all[i.ID]; ok {
			// An empty path is an ambiguous ID. Drop every occurrence.
			idx.all[i.ID] = ""
		} else {
			idx.all[i.ID] = i.Path
		}
	}
	byPath := make(map[string]string)
	conflict := make(map[string]bool)
	var sum int64
	for _, i := range s.Items {
		if strings.TrimSpace(i.ID) == "" || idx.all[i.ID] == "" {
			idx.skipped.Invalid++
			continue
		}
		idx.stats.record(i)
		// Inventory-only rows can overlap their descendants (for example
		// worktrees containing node_modules). Never count them as savings.
		if i.Action == "reveal" {
			continue
		}
		if i.Action != "trash" || (i.Group != "cache" && i.Group != "deps" && i.Group != "ai") ||
			(i.Risk != "low" && i.Risk != "review" && i.Risk != "keep") ||
			!filepath.IsAbs(i.Path) || filepath.Clean(i.Path) != i.Path || i.Path == "/" ||
			strings.ContainsRune(i.Path, 0) || i.Size < 0 || i.Private < 0 || i.Private > i.Size ||
			(v2 && i.Profile != "safe" && i.Profile != "deep" && i.Profile != "manual" && i.Profile != "blocked") {
			idx.skipped.Invalid++
			continue
		}
		if i.Private == 0 || i.Unknown != 0 {
			idx.skipped.Unmeasured++
			continue
		}
		if i.Private > math.MaxInt64-sum {
			return idx, badSnapshot
		}
		sum += i.Private
		idx.pool[i.ID] = i
		p := strings.ToLower(i.Path)
		if id, exists := byPath[p]; exists {
			conflict[i.ID], conflict[id] = true, true
		}
		byPath[p] = i.ID
	}
	// Exclude both sides instead of silently favouring one policy when
	// parent and child are both tagged as movable.
	for p, id := range byPath {
		for p = filepath.Dir(p); p != "/"; p = filepath.Dir(p) {
			if parent, exists := byPath[p]; exists {
				conflict[id], conflict[parent] = true, true
			}
		}
	}
	for id := range conflict {
		delete(idx.pool, id)
	}
	idx.skipped.Overlap = len(conflict)
	return idx, nil
}

func (i item) selectable() bool {
	return i.Risk != "keep" && i.Active == "" && i.Profile != "blocked"
}

func (b *baseline) add(i item, n int64) {
	if !i.selectable() {
		return
	}
	b.Selectable.add(n)
	if i.Risk == "low" {
		b.Low.add(n)
	} else {
		b.Gap.add(n)
	}
}

func (c *current) add(i item, n int64) {
	if !i.selectable() {
		c.Blocked.add(n)
		return
	}
	c.Selectable.add(n)
	if i.Profile == "safe" {
		c.Safe.add(n)
	} else {
		c.SafeGap.add(n)
	}
	if i.Profile == "deep" {
		c.DeepOnly.add(n)
	}
	if i.Profile == "safe" || i.Profile == "deep" {
		c.Deep.add(n)
	} else {
		c.DeepGap.add(n)
	}
}

func (c *comparison) add(a, b item, changed bool) {
	n := min(a.Private, b.Private)
	c.Denominator.add(n)
	c.V1.add(a, n)
	c.V2.add(b, n)
	if a.selectable() && a.Risk == "low" && !b.selectable() {
		c.LowNowProtected.add(n)
	}
	c.SafeDelta = c.V2.Safe.Bytes - c.V1.Low.Bytes
	c.DeepDelta = c.V2.Deep.Bytes - c.V1.Low.Bytes
	if changed {
		c.Changed++
	}
}

func compare(before, after snapshot) (report, error) {
	a, err := build(before, false)
	if err != nil {
		return report{}, err
	}
	b, err := build(after, true)
	if err != nil {
		return report{}, err
	}
	out := report{Coverage: b.stats, SkippedV1: a.skipped, SkippedV2: b.skipped}
	for _, old := range a.pool {
		out.V1.add(old, old.Private)
	}
	for id, now := range b.pool {
		out.V2.add(now, now.Private)
		if now.selectable() && (now.Profile == "safe" || now.Profile == "deep") && now.hasSummary() {
			out.Coverage.DeepSummaries++
		}
		path, seen := a.all[id]
		if !seen {
			out.Added.add(now, now.Private)
			continue
		}
		if path != now.Path {
			out.PathMismatch++
			continue
		}
		old, ok := a.pool[id]
		if now.selectable() && (!ok || !old.selectable()) {
			out.NewlySelectable.add(now.Private)
		}
		if !ok {
			continue
		}
		changed := old.Modified != now.Modified || old.Size != now.Size || old.Private != now.Private
		out.Common.add(old, now, changed)
		if old.selectable() && now.selectable() {
			out.Both.add(old, now, changed)
		}
		if !changed {
			out.Unchanged.add(old, now, false)
		}
	}
	return out, nil
}

func (a amount) String() string {
	return fmt.Sprintf("%d 项（%d 字节，%.3f GiB）", a.Count, a.Bytes, float64(a.Bytes)/(1<<30))
}

func ratio(n, d int64) string {
	if d == 0 {
		return "无样本"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(d))
}

func printText(w io.Writer, r report) {
	p := func(f string, a ...any) { fmt.Fprintf(w, f+"\n", a...) }
	p("按 APFS 独占字节估算，未执行清理。深度包含稳妥，两项不能相加。")
	p("v1 全部可选 %s，低风险一键 %s，差额 %s。", r.V1.Selectable, r.V1.Low, r.V1.Gap)
	p("v2 全部可选 %s，稳妥 %s，差额 %s。", r.V2.Selectable, r.V2.Safe, r.V2.SafeGap)
	p("v2 深度 %s，其中深度新增 %s，距全部可选 %s。另有 %s 受保护。", r.V2.Deep, r.V2.DeepOnly, r.V2.DeepGap, r.V2.Blocked)
	p("v2 新 ID 可选 %s，其中稳妥 %s、深度 %s。旧 ID 本次转为可选 %s。", r.Added.Selectable, r.Added.Safe, r.Added.Deep, r.NewlySelectable)
	p("同 ID 且同路径逐项取两次独占字节较小值。共同样本保留本次新增的保护项。")
	show := func(name string, c comparison) {
		d := c.Denominator.Bytes
		p("%s %s，v1 低风险 %s 占 %s，v2 稳妥 %s 占 %s，深度 %s 占 %s。", name, c.Denominator, c.V1.Low, ratio(c.V1.Low.Bytes, d), c.V2.Safe, ratio(c.V2.Safe.Bytes, d), c.V2.Deep, ratio(c.V2.Deep.Bytes, d))
	}
	show("共同可重建样本", r.Common)
	p("其中 v1 低风险一键会选中、v2 已保护的有 %s。", r.Common.LowNowProtected)
	p("与 v1 低风险相比，共同样本的稳妥推荐量变化为 %+.3f GiB，深度变化为 %+.3f GiB。", float64(r.Common.SafeDelta)/(1<<30), float64(r.Common.DeepDelta)/(1<<30))
	show("其中双方均可选", r.Both)
	show("其中大小、独占和修改时间均未变化", r.Unchanged)
	p("共同样本中 %d 项元数据有变化。路径不符的同 ID 有 %d 项。元数据相同不能证明文件内容完全一致。", r.Common.Changed, r.PathMismatch)
	c := r.Coverage
	p("v2 非空项模型摘要覆盖 %d/%d（%s），其中生成 %d、评分摘选 %d，其余本地规则 %d。", c.Model, c.Items, ratio(int64(c.Model), int64(c.Items)), c.Generated, c.Extractive, c.Rules)
	p("共使用 %d 个 API 服务。深度推荐中 %d/%d 项有模型摘要。", len(c.Services), c.DeepSummaries, r.V2.Deep.Count)
	if c.Analyzing {
		p("v2 快照仍在生成摘要，覆盖统计为阶段结果。")
	}
	p("Codex 会话关联 %d 项，采用任务名或标题 %d 项。按扫描条目计数。", c.CodexLinked, c.CodexTitles)
	p("工作树 %d 个，另有空目录标记 %d 个。有用途说明 %d 个，用途待确认 %d 个，采用 Codex 标题 %d 个，有模型摘要 %d 个。", c.Worktrees, c.Markers, c.TreePurposes, c.TreeUnknown, c.TreeTitles, c.TreeSummaries)
	p("已保护工作树 %d 个。活跃标记 %d、未提交 %d、置顶 %d，原因可重叠。", c.Protected, c.Active, c.Changed, c.Pinned)
	for i, x := range []exclusions{r.SkippedV1, r.SkippedV2} {
		p("v%d 排除异常或重复 %d 项、独占为零或未知 %d 项、路径重叠 %d 项。", i+1, x.Invalid, x.Unmeasured, x.Overlap)
		if x.Warning {
			p("v%d 快照含有扫描警告，覆盖范围可能不完整。", i+1)
		}
	}
}

func read(path string) (snapshot, error) {
	var s snapshot
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return s, badSnapshot
	}
	defer f.Close()
	const maxSize = 64 << 20
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxSize {
		return s, badSnapshot
	}
	d := json.NewDecoder(io.LimitReader(f, maxSize+1))
	if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF {
		return snapshot{}, badSnapshot
	}
	return s, nil
}

func run(args []string, w io.Writer) error {
	machine := len(args) > 0 && args[0] == "-json"
	if machine {
		args = args[1:]
	}
	if len(args) != 2 {
		return errors.New("用法：compare [-json] 第一版快照 第二版快照")
	}
	old, err := read(args[0])
	if err != nil {
		return err
	}
	now, err := read(args[1])
	if err != nil {
		return err
	}
	r, err := compare(old, now)
	if err != nil {
		return err
	}
	if machine {
		return json.NewEncoder(w).Encode(r)
	}
	printText(w, r)
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
