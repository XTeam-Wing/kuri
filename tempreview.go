package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"kuri/internal/advice"
	"kuri/internal/tempfiles"
)

func (a *app) tempMember(q request) (*organization, tempfiles.Entry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy || a.last.Scanning || a.organizer == nil || len(q.IDs) != 1 || q.Path != "" {
		return nil, tempfiles.Entry{}, staleGroup
	}
	g := a.organizer.groups[q.ID]
	if g == nil || g.Area != "temp" {
		return nil, tempfiles.Entry{}, staleGroup
	}
	e, ok := g.temp[q.IDs[0]]
	if !ok {
		return nil, tempfiles.Entry{}, staleGroup
	}
	return g, e, nil
}

func (a *app) previewTemp(ctx context.Context, q request) (*manualPermit, error) {
	g, e, err := a.tempMember(q)
	if err != nil || !e.Manual || !e.Dir || e.Eligible {
		return nil, staleGroup
	}
	roots := a.tempRoots()
	if err = tempfiles.CheckManual(ctx, roots, e); err != nil || !sameTemp(e) {
		return nil, staleGroup
	}
	usage := a.tempUsage(ctx, a.home, rootPaths(roots)...)
	if why := usage.Reason(e.Path); why != "" {
		return nil, errors.New(why)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.organizer == nil || a.organizer.groups[q.ID] != g || a.busy || ctx.Err() != nil {
		return nil, staleGroup
	}
	name := filepath.Base(e.Path)
	p := manualPermit{ID: e.ID, Ticket: randomID(), Name: name, Basename: name, Path: e.Path, Size: e.Size, Private: e.Private,
		Modified: e.Modified, Files: e.Files, Impact: "将移走整个临时工作目录，未另行保存的脚本和成果可能无法重建。",
		Warning: e.Caution, expires: time.Now().Add(3 * time.Minute)}
	g.single = &p
	return &p, nil
}

func tempHint(kind string) string {
	switch {
	case strings.Contains(kind, "界面验收"), strings.Contains(kind, "网页开发"):
		return "先核对要保留的截图、页面和脚本，避免丢失验收记录。"
	case strings.Contains(kind, "构建"), strings.Contains(kind, "测试"):
		return "检查构建或测试是否已结束，并确认结果能否重新生成。"
	case strings.Contains(kind, "持久化"), strings.Contains(kind, "仓库"):
		return "这里可能有项目副本或持久数据，先核对本地改动和备份位置。"
	case strings.Contains(kind, "源码"), strings.Contains(kind, "脚本"):
		return "先确认脚本是否已经保存在项目仓库，临时目录可能保留唯一的修改。"
	case strings.Contains(kind, "空临时"):
		return "空目录几乎不占空间。若要腾出容量，优先看构建产物和下载文件。"
	case strings.Contains(kind, "日志"):
		return "日志可能只在上一次运行时生成，先确认不再需要排查或回放记录。"
	case strings.Contains(kind, "依赖"):
		return "依赖可能需要联网重装，请先核对项目及锁文件。"
	case strings.Contains(kind, "凭据"), strings.Contains(kind, "隐藏"), strings.Contains(kind, "系统"):
		return "存在需保护的内容，请先在原应用核实用途。"
	case strings.Contains(kind, "下载"), strings.Contains(kind, "缓存"):
		return "移走后可能需要重新下载或生成。先确认原版本仍可获取。"
	}
	return "请先确认文件由哪个任务生成，修改时间不能证明已经闲置。"
}

func (a *app) analyzeTemp(ctx context.Context, q request) (itemAnalysis, error) {
	var out itemAnalysis
	g, e, err := a.tempMember(q)
	if err != nil {
		return out, err
	}
	if !a.reviewLock.TryLock() {
		return out, errors.New("正在分析其他目标，请稍后再试")
	}
	defer a.reviewLock.Unlock()
	roots := a.tempRoots()
	if !trustedParent(roots, filepath.Dir(e.Path)) || !sameTemp(e) {
		return out, staleGroup
	}
	if e.Eligible {
		err = tempfiles.Check(ctx, roots, e)
	} else if e.Manual {
		err = tempfiles.CheckManual(ctx, roots, e)
	}
	if err != nil {
		return out, staleGroup
	}
	status := a.tempUsage(ctx, a.home, rootPaths(roots)...).Reason(e.Path)
	out = itemAnalysis{Purpose: e.Purpose, Files: e.Files, Modified: e.Modified, Size: e.Size, Private: e.Private,
		Active: status, Warning: e.Caution, Reason: e.Reason, Provider: "rules", Method: "rules"}
	out.AI = tempHint(e.Purpose)
	if status != "" {
		out.Reason = status
		out.AI = "当前无法确认空闲，先结束关联任务再核对。"
	} else if e.Size > 0 && e.Private < e.Size/2 {
		out.AI += " 独占空间不足目录占用的一半。"
	}
	if !e.Manual && !e.Eligible {
		out.Reason += " 受保护项目使用本次归类时的用量。"
	}
	row := autoCandidate{Kind: "protected", Tag: e.Kind, Size: e.Size, Private: e.Private, Modified: e.Modified, Reason: e.Reason}
	if e.Eligible && status == "" {
		row.Kind = "temp"
	}
	out.explain(ctx, q, newAutoEvidence(row, advice.Item{Files: e.Files, Active: status}, tempSignal(e.Purpose, e.Size, e.Private, e.Unknown), time.Now()))
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.organizer == nil || a.organizer.groups[q.ID] != g || ctx.Err() != nil {
		return itemAnalysis{}, staleGroup
	}
	return out, nil
}
