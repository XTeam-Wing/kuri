package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"kuri/internal/activity"
	"kuri/internal/advice"
	"kuri/internal/localmodel"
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

// Keep all three suggestions factual and feasible. Qwen ranks the most
// relevant one using aggregate observations only. A label never grants a
// capability, and a missing model leaves the evidence visible on its own.
func (g *organization) insight(now int64) localmodel.Input {
	e := g.evidence(now)
	choices := []string{}
	var subject string
	if g.Area == "code" {
		subject = "项目目录"
		switch {
		case e.linked > 0:
			g.Reason = fmt.Sprintf("Git 确认有 %d 棵附加工作树，对应 %d 个不同提交。它们共用仓库历史，各自保留工作文件。", e.linked, e.heads)
			if g.Dirty > 0 {
				choices = append(choices, fmt.Sprintf("%d 棵有本地改动，先核对分支和未跟踪文件，保留尚未交付的成果。", g.Dirty))
			}
			if g.Artifacts > 0 {
				choices = append(choices, fmt.Sprintf("先看 %d 棵工作树里的独立产物，能保留代码和分支，只核对不再需要的文件。", g.Artifacts))
			}
			if g.Eligible > 0 {
				choices = append(choices, fmt.Sprintf("优先核对已通过预检的 %d 棵工作树。先确认任务完成，再逐棵移走，保留分支。", g.Eligible))
			}
			if e.heads > 0 && e.heads < e.linked {
				choices = append(choices, "部分工作树指向相同提交，先比对忽略项和分支。相同提交也可能留下不同的本地成果。")
			}
			choices = append(choices, "目录增多符合并行任务单独检出的特征。后续可统一放在工作树专用目录，任务结束时核对归档。",
				"按分支和任务用途核对每棵工作树。目录名称相似不足以认定内容重复。",
				"主仓库与工作树共享版本历史，移走工作目录前要先核对本地独有的文件。")
		case g.Kind == "登记异常":
			g.Reason = "本地 Git 登记和目录标记无法相互验证，未归入其他项目。"
		case g.Kind == "独立仓库":
			g.Reason = "这些仓库拥有各自的 Git 元数据，没有可核实的关联工作树。"
		case g.Kind == "仓库工作树":
			g.Reason = "此主仓库有工作树登记，但本层没有匹配的附加目录。"
		default:
			g.Reason = "顶层未找到 Git 标记，目录也可能包含未纳入版本管理的资料。"
		}
		choices = append(choices, "先核实项目归属和本地改动，不能凭目录名判断是否重复。", "缺少能证明副本可替代的证据，优先保留原目录。", "先核对项目用途与备份情况，再考虑是否需要整理。")
	} else {
		subject = g.Kind
		g.Reason = fmt.Sprintf("%d 项在近一天有变动，%d 项已超过七天。", e.recent, e.old)
		if g.Title != g.Kind {
			g.Reason = "按共同名称前缀归组，无法确认创建程序。" + g.Reason
		}
		if g.Empty == 0 {
			choices = append(choices, tempPerspectives(g.Kind)...)
			if g.Manual != 0 {
				choices = append(choices, fmt.Sprintf("%d 个目录可逐一决定是否移走。先看独占空间，确认任务成果另有保存后再核对目录名。", g.Manual))
			}
		}
		if g.Empty > 0 {
			g.Reason += fmt.Sprintf("有 %d 个空目录，整理它们主要减少目录数量。", g.Empty)
			choices = append(choices, "这些空目录符合工具按任务建立临时工作区的模式。后续让任务在退出时回收自己创建的目录。", "空目录几乎不占数据空间。若要释放容量，优先看占用较大的构建和下载项。", "只核对已经结束的临时任务，同名模式不能证明目录已闲置。")
		}
		if e.scripts+e.web >= 4 || e.logs >= 5 {
			g.Reason += fmt.Sprintf("其中脚本 %d 项，网页或结构化文件 %d 项，日志及输出 %d 项。", e.scripts, e.web, e.logs)
		}
		if e.scripts >= 3 && e.web >= 3 {
			choices = append(choices, "脚本和网页或结构化文件集中出现，可能来自多轮任务。每次任务只建一个临时目录，结束时保留必要结果。")
		}
		if e.peak >= 5 {
			g.Reason += fmt.Sprintf("最多有 %d 项在同一小时更新。", e.peak)
			choices = append(choices, "多项集中在同一小时更新，可能属于同一批任务。先核对任务是否结束，避免打断仍在使用的流程。")
		}
		switch g.Kind {
		case "构建产物", "测试产物":
			choices = append(choices, "这组符合构建或测试产生中间文件的特征。先确认能够重跑，并保留需要回放的结果。")
		case "下载缓存", "应用缓存":
			choices = append(choices, "移走后可能需要重新下载或生成。优先核对旧版本，再检查是否依赖离线环境。")
		case "日志":
			choices = append(choices, "日志可能是排查问题的唯一依据，优先核对已结束任务的旧日志。")
		case "系统保留", "受保护数据":
			choices = append(choices, "这组可能含系统状态、脚本或项目资料，不能仅凭临时目录的位置认定可重建。")
		}
		if g.Active > 0 {
			choices = append(choices, "发现仍被进程使用的项目，先在对应应用结束任务，之后再刷新归类。")
		}
		if g.Eligible > 0 {
			choices = append(choices, fmt.Sprintf("先从 %d 个通过初步核对的项目中挑选。移动前还会复查占用和内容变化。", g.Eligible))
		}
		choices = append(choices, "临时目录里也可能有任务成果，先核对用途，再判断是否需要保留。", "最近修改时间不能代表最后使用时间。可按活跃状态排除仍在使用的项目。", "建议将每次任务的文件集中到单独的临时目录，任务完成时只回收自己创建的内容。")
	}
	brief := fmt.Sprintf("%s共 %d 项，已登记 %d 棵工作树，%d 个不同提交，有改动 %d 项，活跃 %d 项，可核对 %d 项，含可核对产物 %d 棵。占用 %d MB，可核对独占 %d MB，产物独占 %d MB。空目录 %d 个，最近一天变动 %d 项，超过七天 %d 项，同一小时更新最多 %d 项。脚本 %d 项，网页或结构化文件 %d 项，压缩或安装包 %d 项，日志输出 %d 项。", subject, g.Count, e.linked, e.heads, g.Dirty, g.Active, g.Eligible, g.Artifacts, g.Size/1e6, g.Private/1e6, g.ArtifactBytes/1e6, g.Empty, e.recent, e.old, e.peak, e.scripts, e.web, e.packages, e.logs)
	return localmodel.Input{ID: g.ID, Brief: brief, Choices: choices[:3]}
}
