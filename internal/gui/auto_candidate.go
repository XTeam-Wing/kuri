package gui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"kuri/internal/advice"
	"kuri/internal/assessment"
	"kuri/internal/engine"
)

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

func explainCandidate(row *autoCandidate, item advice.Item, g *organization) assessment.Signal {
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
		return assessment.Signal{Purpose: autoArtifactLabel(row.Tag), Allocated: assessment.Band(row.Size), Exclusive: assessment.Band(row.Private)}
	default:
		row.Selected = row.Kind == "cache" && autoCache(item) && item.Group != "deps" && !strings.Contains(item.Name, "日志")
		if row.Reason == "" {
			row.Reason = "已核对目录身份和独占空间。"
		}
		return assessment.Anonymize(item)
	}
}

func newAutoEvidence(row autoCandidate, item advice.Item, metric assessment.Signal, now time.Time) assessment.Evidence {
	local := assessment.Candidate{
		Kind: row.Kind, Tag: row.Tag, Name: row.Name, Batch: row.batch,
		Modified: row.Modified, Size: row.Size, Private: row.Private,
		Log: strings.Contains(row.Reason, "日志"),
		Eligible: row.Kind == "cache" && autoCache(item) ||
			row.Kind == "artifact" && canReviewArtifacts(item) ||
			row.Kind == "temp",
	}
	return assessment.NewEvidence(local, item, metric, now)
}

func (v *autoReview) add(row autoCandidate, item advice.Item, metric assessment.Signal, now time.Time) {
	s := newAutoEvidence(row, item, metric, now)
	row.Selected = row.Selected && s.CanRecommend()
	if !s.Valid() {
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
	r := autoCandidate{
		ID: "view-" + i.ID, ItemID: i.ID, Kind: "protected", Tag: i.Group,
		Name: i.Name, Path: i.Path, Owner: itemOwner(i),
		Size: i.Size, Private: i.Private, Modified: i.Modified,
		Purpose: i.Purpose, Reason: i.Reason, Impact: i.Impact,
	}
	switch i.Group {
	case "worktree", "cache", "ai", "deps":
		r.Force = i.ID != "" && i.Path != "" && i.Inode != 0
	case "docker":
		r.Force = engine.VolumePurpose(i) != "" && i.VolumeCreated > 0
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
		label := assessment.BatchSpread
		switch {
		case last-first <= 3600:
			label = assessment.BatchHour
		case last-first <= 86400:
			label = assessment.BatchDay
		}
		for _, i := range indices {
			rows[i].batch = label
		}
	}
}
