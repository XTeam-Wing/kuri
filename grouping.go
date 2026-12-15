package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"kuri/internal/activity"
	"kuri/internal/advice"
	"kuri/internal/tempfiles"
)

func codeGroups(groups map[string]*organization, entries []advice.WorkspaceEntry, items []advice.Item, use *activity.Snapshot) {
	byID := map[string]advice.Item{}
	for _, item := range items {
		byID[item.ID] = item
	}
	for _, e := range entries {
		root := filepath.Dir(e.Path)
		key := "code\x00" + root + "\x00" + e.Type
		title, kind := e.Type, e.Type
		if e.Registered || e.Main {
			key = "project\x00" + root + "\x00" + e.Primary
			title, kind = e.Project, "仓库工作树"
		}
		g := groups[key]
		if g == nil {
			g = &organization{groupSummary: groupSummary{Area: "code", Title: title, Subtitle: root, Root: root, Kind: kind}}
			groups[key] = g
		}
		m := member{ID: randomID(), Path: e.Path, Name: filepath.Base(e.Path), Kind: e.Type, Branch: e.Branch,
			Purpose: e.Purpose, Head: e.Head, Modified: e.Modified, Size: e.Size, Private: e.Private, Main: e.Main, Dirty: e.Dirty, Reason: e.Source}
		status := use.Reason(e.Path)
		if item, ok := byID[e.ID]; ok && e.ID != "" && e.Registered && item.Path == e.Path && item.Group == "worktree" {
			m.TreeID = e.ID
			if item.Active != "" {
				status = item.Active
			}
			m.Eligible = status == "" && item.TreeCheck == "ready" && item.Risk == "review" && eligible(item)
			if item.Ignored > 0 {
				g.Ignored++
			}
			if status == "" && canReviewArtifacts(item) {
				m.ArtifactBytes = item.ArtifactBytes
			}
			m.Reason += "。" + item.Reason
		}
		if status != "" {
			m.Active = use != nil && use.Complete
			m.Reason += " " + status
		}
		g.add(m)
	}
}

// A suffix or a repeated token is evidence of a naming convention, not
// evidence of the creator. These tokens are never sent to a model.
var familyPattern = regexp.MustCompile(`^([a-zA-Z]{3,20})(?:[_.-]|[0-9])`)

func tempFamily(path string) string {
	m := familyPattern.FindStringSubmatch(filepath.Base(path))
	if len(m) != 2 {
		return ""
	}
	name := strings.ToLower(m[1])
	switch name {
	case "tmp", "temp", "key", "secret", "token", "password", "auth", "private", "session", "ssh", "env", "com", "org", "net", "www", "api", "data":
		return ""
	}
	return name
}

func tempGroups(groups map[string]*organization, roots []tempfiles.Root, entries []tempfiles.Entry, use *activity.Snapshot) {
	labels := map[string]string{}
	for _, r := range roots {
		labels[r.Path] = r.Label
	}
	families := map[string]int{}
	for _, e := range entries {
		if p := tempFamily(e.Path); p != "" {
			families[filepath.Dir(e.Path)+"\x00"+p]++
		}
	}
	for _, e := range entries {
		parent := filepath.Dir(e.Path)
		label, exists := labels[parent]
		if !exists {
			continue
		}
		scope := "$TMPDIR"
		if parent == "/private/tmp" {
			scope = "/tmp"
		}
		kind := e.Kind
		if e.Dir && e.Purpose != "" && (e.Manual || e.Empty || kind == "受保护数据" || kind == "其他临时项") {
			kind = e.Purpose
		}
		if e.Empty {
			kind = "空临时目录"
		}
		title := kind
		if p := tempFamily(e.Path); p != "" && families[parent+"\x00"+p] >= 15 && e.Kind != "系统保留" && !e.Empty {
			title = p + " · " + kind
		}
		key := "temp\x00" + parent + "\x00" + title
		g := groups[key]
		if g == nil {
			g = &organization{groupSummary: groupSummary{Area: "temp", Title: title, Subtitle: label, Root: scope, Kind: kind}, temp: map[string]tempfiles.Entry{}}
			groups[key] = g
		}
		reason := e.Reason
		if e.Caution != "" {
			reason = e.Caution
		}
		why := use.Reason(e.Path)
		if why != "" {
			e.Eligible = false
			e.Manual = false
			reason = why
		}
		// Only an actually empty, fully inspected, temporary directory
		// qualifies for the count, even when it is too recent to move.
		if e.Empty {
			g.Empty++
		}
		g.temp[e.ID] = e
		g.add(member{ID: e.ID, Path: e.Path, Name: filepath.Base(e.Path), Kind: kind, Reason: reason, Purpose: e.Purpose, Warning: e.Caution, Manual: e.Manual,
			Size: e.Size, Private: e.Private, Modified: e.Modified, Eligible: e.Eligible, Active: why != "" && use != nil && use.Complete})
	}
}

type groupEvidence struct {
	linked, heads, recent, old, peak, scripts, logs, packages, web int
}

func (g *organization) evidence(now int64) groupEvidence {
	var e groupEvidence
	heads := map[string]bool{}
	hours := map[int64]int{}
	for _, m := range g.members {
		if m.Kind == "关联工作树" {
			e.linked++
			if m.Head != "" {
				heads[m.Head] = true
			}
		}
		if m.Modified > 0 {
			hour := m.Modified / 3600
			hours[hour]++
			e.peak = max(e.peak, hours[hour])
			if now-m.Modified < int64(24*time.Hour/time.Second) {
				e.recent++
			}
			if now-m.Modified >= 7*86400 {
				e.old++
			}
		}
		switch strings.ToLower(filepath.Ext(m.Name)) {
		case ".py", ".sh", ".js", ".php", ".rb", ".ps1":
			e.scripts++
		case ".log", ".out", ".trace":
			e.logs++
		case ".html", ".htm", ".xml", ".json":
			e.web++
		case ".zip", ".tar", ".gz", ".xz", ".whl", ".deb":
			e.packages++
		}
	}
	e.heads = len(heads)
	return e
}

// These explanations stay on the Mac. Group API calls use groupSignal only.
func (g *organization) insight(now int64) string {
	e := g.evidence(now)
	if g.Area == "code" {
		if e.linked > 0 {
			g.Reason = fmt.Sprintf("Git 确认有 %d 棵附加工作树，对应 %d 个不同提交。它们共用仓库历史，各自保留工作文件。", e.linked, e.heads)
			switch {
			case g.Dirty > 0:
				return fmt.Sprintf("%d 棵有本地改动，先核对分支和未跟踪文件，保留尚未交付的成果。", g.Dirty)
			case g.Artifacts > 0:
				return fmt.Sprintf("可单独核对 %d 棵工作树里的产物，保留代码和分支。", g.Artifacts)
			case g.Eligible > 0:
				return fmt.Sprintf("%d 棵工作树通过初步核对。请先确认任务已完成，移动后分支仍保留。", g.Eligible)
			case e.heads > 0 && e.heads < e.linked:
				return "部分工作树指向相同提交，忽略项和本地成果仍可能不同。"
			default:
				return "并行开发可能产生多个工作副本。请按分支和任务用途核对，目录名称相似不足以认定重复。"
			}
		}
		switch g.Kind {
		case "登记异常":
			g.Reason = "本地 Git 登记和目录标记无法相互验证，未归入其他项目。"
		case "独立仓库":
			g.Reason = "这些仓库拥有各自的 Git 元数据，没有可核实的关联工作树。"
		case "仓库工作树":
			g.Reason = "此主仓库有工作树登记，但本层没有匹配的附加目录。"
		default:
			g.Reason = "顶层未找到 Git 标记，目录也可能包含未纳入版本管理的资料。"
		}
		return "先核实项目归属和本地改动，不能凭目录名判断是否重复。"
	}
	g.Reason = fmt.Sprintf("%d 项在近一天有变动，%d 项已超过七天。", e.recent, e.old)
	if g.Title != g.Kind {
		g.Reason = "按共同名称前缀归组，无法确认创建程序。" + g.Reason
	}
	if g.Empty > 0 {
		g.Reason += fmt.Sprintf("有 %d 个空目录。", g.Empty)
	}
	if e.scripts+e.web >= 4 || e.logs >= 5 || e.packages >= 5 {
		g.Reason += fmt.Sprintf("脚本 %d 项，网页或结构化文件 %d 项，日志 %d 项，压缩包与安装包 %d 项。", e.scripts, e.web, e.logs, e.packages)
	}
	if e.peak >= 5 {
		g.Reason += fmt.Sprintf("最多有 %d 项在同一小时更新。", e.peak)
	}
	return tempHint(g.Kind)
}
