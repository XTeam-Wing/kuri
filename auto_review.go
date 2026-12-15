package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"kuri/internal/advice"
)

// The review is a presentation layer over a narrower server-owned movement
// ticket. Read-only rows never become sources, even if their IDs are posted.
type autoReview struct {
	Ticket   string          `json:"ticket"`
	Expires  int64           `json:"expires"`
	Rows     []autoCandidate `json:"rows"`
	Warning  string          `json:"warning,omitempty"`
	Total    int             `json:"total"`
	Priority int             `json:"priority"`
	queue    []autoEvidence
	bySignal map[autoEvidence][]int
	offset   int
	model    string
	failures int
}

type autoUpdate struct {
	ID       string `json:"id"`
	AI       string `json:"ai"`
	Provider string `json:"provider"`
	Selected bool   `json:"selected"`
	Reason   string `json:"reason"`
}
type autoBatch struct {
	Updates   []autoUpdate `json:"updates"`
	Total     int          `json:"total"`
	Completed int          `json:"completed"`
	Warning   string       `json:"warning,omitempty"`
}

func autoArtifactLabel(tag string) string {
	switch tag {
	case "测试记录":
		return "工作树测试记录"
	case "日志":
		return "工作树调试日志"
	case "下载分片":
		return "工作树下载分片"
	case "压缩包":
		return "工作树压缩包"
	case "下载包":
		return "工作树安装包"
	case "工具缓存":
		return "工作树工具缓存"
	default:
		return "工作树本地产物"
	}
}

func itemOwner(item advice.Item) string {
	if item.Owner != "" {
		return item.Owner
	}
	if item.Group == "docker" {
		if strings.Contains(item.Path, "/Kiri") {
			return "Kiri · 本机容器引擎"
		}
		return "Docker · 本机容器引擎"
	}
	if item.Group == "worktree" {
		project := item.Project
		if project == "" {
			project = filepath.Base(item.Path)
		}
		if item.Origin == "Codex" {
			return project + " · Codex " + filepath.Base(filepath.Dir(item.Path))
		}
		if item.Origin != "" {
			return project + " · " + item.Origin
		}
		return project + " · Git 工作树"
	}
	if filepath.Base(item.Path) == "node_modules" {
		if item.Project != "" {
			return item.Project
		}
		return filepath.Base(filepath.Dir(item.Path)) + " · 项目依赖"
	}
	if item.Project != "" {
		return item.Project
	}
	if app, _, ok := strings.Cut(item.Name, " "); ok {
		return app
	}
	switch item.Icon {
	case "lark":
		return "飞书"
	case "wechat":
		return "微信"
	case "codex":
		return "Codex"
	case "go":
		return "Go 工具链"
	case "chrome":
		return "Chrome"
	}
	return "按应用目录识别"
}

func explainCandidate(row *autoCandidate, item advice.Item, g *organization) signal {
	row.Owner = itemOwner(item)
	switch row.Kind {
	case "temp":
		row.Owner = "临时目录 · 创建程序未知"
		if g != nil {
			row.Owner = g.Root + " · " + g.Title
			if g.Title != g.Kind {
				row.Owner += "（按前缀归类）"
			}
		}
		if row.Purpose == "" {
			row.Purpose = row.Tag
		}
		row.Impact = tempHint(row.Purpose)
		row.Selected = (row.Tag == "应用缓存" || row.Tag == "构建产物") && !strings.Contains(row.Reason, "日志")
		return tempSignal(row.Purpose, row.Size, row.Private, 0)
	case "artifact":
		row.Impact = row.Reason
		row.Purpose = row.Tag
		if item.Purpose != "" {
			origin := item.Purpose
			if strings.Contains(item.Source, "推断") || strings.Contains(item.Source, "参考") {
				origin += "（推测）"
			}
			row.Purpose = origin + " · " + row.Tag
		}
		row.Reason = "Git 忽略的 .local 产物，至少 72 小时未修改。保留代码和分支。"
		if row.batch != "" {
			row.Reason += " 同目录有" + row.batch + "。"
		}
		row.Selected = row.Tag == "工具缓存" || row.Tag == "下载包" || row.Tag == "下载分片"
		if item.Changed > 0 || item.Untracked > 0 {
			row.Reason += " 仅选文件，保留工作树中的其他改动。"
		}
		return signal{autoArtifactLabel(row.Tag), band(row.Size), band(row.Private)}
	default:
		row.Selected = row.Kind == "cache" && autoCache(item) && item.Group != "deps" && !strings.Contains(item.Name, "日志")
		if row.Reason == "" {
			row.Reason = "已核对目录身份和独占空间。"
		}
		return anonymize(item)
	}
}

func (v *autoReview) add(row autoCandidate, item advice.Item, metric signal, now time.Time) {
	s := newAutoEvidence(row, item, metric, now)
	row.Selected = row.Selected && s.canRecommend()
	if !s.valid() {
		row.Selected = false
		row.Reason += " 用途或状态不完整，仅保留规则说明。"
		v.Rows = append(v.Rows, row)
		return
	}
	if _, ok := v.bySignal[s]; !ok {
		v.queue = append(v.queue, s)
	}
	v.bySignal[s] = append(v.bySignal[s], len(v.Rows))
	v.Rows = append(v.Rows, row)
}

// A manual row can request a separate force preview by scan ID. It never
// enters autoPlan.sources or accepts an AI preselection.
func manualRow(i advice.Item) autoCandidate {
	r := autoCandidate{ID: "view-" + i.ID, ItemID: i.ID, Kind: "protected", Tag: i.Group, Name: i.Name, Path: i.Path, Owner: itemOwner(i), Size: i.Size, Private: i.Private, Modified: i.Modified, Purpose: i.Purpose, Reason: i.Reason, Impact: i.Impact}
	switch i.Group {
	case "worktree", "cache", "ai", "deps":
		r.Force = i.ID != "" && i.Path != "" && i.Inode != 0
	case "docker":
		r.Force = dockerVolumePurpose(i) != "" && i.VolumeCreated > 0
	}
	switch {
	case i.Group == "docker":
		// Engine usage is a separate accounting domain. The host folder is
		// not the path of a volume and should never be presented as its target.
		if filepath.Base(i.Path) != "data.img" {
			r.Path = ""
			r.Private = 0
		}
		if i.Source != "" {
			r.Reason = i.Source + "。" + r.Reason
		}
	case i.Group == "worktree":
		r.Reason = fmt.Sprintf("本地改动 %d 项，未跟踪 %d 项。%s", i.Changed, i.Untracked, i.Reason)
		if i.Active != "" {
			r.Reason += " " + i.Active
		}
		if i.Ignored > 0 {
			r.Impact = "整树删除包含忽略项，主仓库和分支保留。"
		}
	case i.Active != "":
		r.Reason = i.Active
	case autoCache(i):
		r.Reason = "不自动预选，手动删除将移除整个目录。" + i.Reason
	case i.ManualAllowed:
		r.Reason = "手动删除会移除整个目录。" + i.Reason
	}
	return r
}

// A cluster of downloads in one folder may explain a build or test run.
// Count only eligible siblings, never enumerate more of the user's files.
// A cluster alone cannot authorize or preselect a deletion.
func labelArtifactBatches(rows []autoCandidate, now time.Time) {
	type folder struct{ tree, parent, kind string }
	groups := make(map[folder][]int)
	for i, r := range rows {
		if r.Kind != "artifact" || r.ItemID == "" || r.Modified <= 0 || r.Modified > now.Unix() {
			continue
		}
		key := folder{r.ItemID, filepath.Dir(r.Path), r.Tag}
		groups[key] = append(groups[key], i)
	}
	for _, indices := range groups {
		if len(indices) < 3 {
			continue
		}
		first, last := rows[indices[0]].Modified, rows[indices[0]].Modified
		for _, i := range indices {
			first = min(first, rows[i].Modified)
			last = max(last, rows[i].Modified)
		}
		label := batchBands[3]
		switch {
		case last-first <= 3600:
			label = batchBands[1]
		case last-first <= 86400:
			label = batchBands[2]
		}
		for _, i := range indices {
			rows[i].batch = label
		}
	}
}

func (a *app) prepareReview(ctx context.Context) (*autoReview, error) {
	p, err := a.previewAuto(ctx)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.validAuto(p.Ticket) || ctx.Err() != nil {
		return nil, staleAuto
	}
	v := &autoReview{Ticket: p.Ticket, Expires: p.Expires, Warning: p.Warning, Rows: []autoCandidate{}, bySignal: map[autoEvidence][]int{}}
	if p.Omitted > 0 {
		v.Warning += fmt.Sprintf("有 %d 项未进入常规清单，含重复或需单独核对的项目。", p.Omitted)
	}
	now := time.Now()
	labelArtifactBatches(p.Items, now)
	included := map[string]bool{}
	for _, r := range p.Items {
		var g *organization
		if r.Kind == "temp" && a.organizer != nil {
			g = a.organizer.groups[r.ItemID]
		}
		item := a.items[r.ItemID]
		if g != nil && a.autoPlan != nil {
			if temp := a.autoPlan.sources[r.ID].temp; temp != nil {
				item.Files = temp.Files
			}
		}
		sig := explainCandidate(&r, item, g)
		if r.Kind == "cache" {
			included[r.ItemID] = true
		}
		v.add(r, item, sig, now)
	}
	// Keep large non-candidates visible, separately from the executable list.
	large := a.list()
	slices.SortFunc(large, func(l, r advice.Item) int {
		if l.Size > r.Size {
			return -1
		}
		if l.Size < r.Size {
			return 1
		}
		return strings.Compare(l.ID, r.ID)
	})
	for _, item := range large {
		if reason := p.blocked[item.ID]; reason != "" {
			item.Active = reason
		}
		if included[item.ID] || item.Size <= 0 || (item.Size < 100_000_000 && item.Group != "worktree" && item.Group != "docker" && !item.ManualAllowed && p.blocked[item.ID] == "") {
			continue
		}
		v.add(manualRow(item), item, anonymize(item), now)
	}
	if a.organizer != nil {
		for _, g := range a.organizer.groups {
			if g.Area != "temp" {
				continue
			}
			for _, m := range g.members {
				if m.Eligible || m.Size < 100_000_000 {
					continue
				}
				row := autoCandidate{ID: "temp-" + m.ID, Kind: "protected", ItemID: g.ID, Name: m.Name, Path: m.Path, Owner: g.Root + " · " + g.Title, Purpose: m.Purpose, Reason: m.Reason, Impact: tempHint(m.Purpose), Size: m.Size, Private: m.Private, Modified: m.Modified}
				if m.Manual {
					row.Reason = "包含可能无法重建的内容，请在临时目录中单独核对。" + row.Reason
				}
				temp := g.temp[m.ID]
				item := advice.Item{Files: temp.Files}

				v.add(row, item, tempSignal(m.Purpose, m.Size, m.Private, temp.Unknown), now)
			}
		}
	}
	// Evaluate selectable recommendations first. Once this prefix is
	// complete, the UI can accept edits while explanations finish.
	var first, rest []autoEvidence
	for _, e := range v.queue {
		if slices.ContainsFunc(v.bySignal[e], func(n int) bool { return v.Rows[n].Selected }) {
			first = append(first, e)
		} else {
			rest = append(rest, e)
		}
	}
	v.Priority = len(first)
	v.queue = append(first, rest...)
	v.Total = len(v.queue)
	a.autoReview = v
	view := *v
	view.Rows = slices.Clone(v.Rows)
	return &view, nil
}

// Caller holds a.mu. Never accept a stale review from an older scan.
func (a *app) validAuto(ticket string) bool {
	return a.autoPlan != nil && ticket != "" && a.autoPlan.Ticket == ticket && !a.busy && !a.last.Scanning && a.generation == a.autoPlan.revision && time.Now().Unix() < a.autoPlan.Expires
}

// One bounded request at a time, with cancellation between batches. A failed
// call is not retried. Cached decisions live only for this process and model.
func (a *app) assessNext(ctx context.Context, q request, client *http.Client) (autoBatch, error) {
	out := autoBatch{Updates: []autoUpdate{}}
	config, err := normalizeProvider(q.providerConfig)
	if err != nil {
		return out, err
	}
	if !validKey(q.Key) {
		return out, errors.New("请先输入 API Key")
	}
	if !a.reviewLock.TryLock() {
		return out, errors.New("另一项 AI 分析正在进行")
	}
	defer a.reviewLock.Unlock()
	model := config.cacheID()
	a.mu.Lock()
	v := a.autoReview
	if v == nil || v.Ticket != q.Confirm || !a.validAuto(q.Confirm) || (v.model != "" && v.model != model) {
		a.mu.Unlock()
		return out, staleAuto
	}
	v.model = model
	if model != a.autoModel || a.autoMemo == nil {
		a.autoModel = model
		a.autoMemo = make(map[autoEvidence]autoAssessment)
	}
	begin := v.offset
	end := begin
	var inputs []autoEvidence
	limit := v.Total
	if begin < v.Priority {
		limit = v.Priority
	}
	for end < limit && len(inputs) < 6 {
		sig := v.queue[end]
		if _, ok := a.autoMemo[sig]; !ok {
			inputs = append(inputs, sig)
		}
		end++
	}
	a.mu.Unlock()
	results, problem := autoAssess(ctx, config, q.Key, client, inputs)
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if a.autoReview != v || !a.validAuto(q.Confirm) {
		return out, staleAuto
	}
	for i, r := range results {
		if r.Summary != "" {
			a.autoMemo[inputs[i]] = r
		}
	}
	if errors.Is(problem, errCloudDenied) || problem != nil && len(inputs) > 0 && len(results) == len(inputs) && !slices.ContainsFunc(results, func(r autoAssessment) bool { return r.Summary != "" }) {
		// Stop scheduling requests on a rejected key or a wholly unusable batch.
		end = v.Total
	}
	for _, s := range v.queue[begin:end] {
		decision, ok := a.autoMemo[s]
		if !ok {
			v.failures++
		}
		for _, idx := range v.bySignal[s] {
			r := &v.Rows[idx]
			if !ok || decision.Review {
				if r.Selected && ok {
					r.Reason = "AI 建议复核。" + r.Reason
				}
				r.Selected = false
			}
			if ok {
				r.AI, r.Provider, r.Method = decision.Summary, config.Provider, "generated"
			}
			out.Updates = append(out.Updates, autoUpdate{r.ID, r.AI, r.Provider, r.Selected, r.Reason})
		}
	}
	v.offset = end
	out.Total = v.Total
	out.Completed = end
	if v.failures > 0 {
		out.Warning = fmt.Sprintf("%d 组未完成 AI 评估，已取消这些项目的预选。", v.failures)
	}
	if errors.Is(problem, errCloudDenied) {
		out.Warning += errCloudDenied.Error()
	}
	return out, nil
}
