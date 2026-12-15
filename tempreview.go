package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"kuri/internal/localmodel"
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

func tempPerspectives(kind string) []string {
	switch {
	case strings.Contains(kind, "界面验收"), strings.Contains(kind, "网页开发"):
		return []string{"图片、网页或日志的组合符合界面调试和验收任务。核对要保留的截图和脚本，避免整组处理。", "后续将截图、页面和运行日志写进同一个任务目录，验收完成后只归档最终证据。"}
	case strings.Contains(kind, "构建"), strings.Contains(kind, "测试"):
		return []string{"这类工作区常由一次构建或测试产生。先核对是否还有任务在用，以及结果能否重新生成。"}
	case strings.Contains(kind, "持久化"), strings.Contains(kind, "仓库"):
		return []string{"临时路径里也可能有长期项目或数据。优先核对工作副本和备份位置，不把它当作普通缓存。"}
	case strings.Contains(kind, "源码"), strings.Contains(kind, "脚本"):
		return []string{"先确认脚本是否已经保存在项目仓库，临时工作区可能保留唯一的修改。"}
	case strings.Contains(kind, "空临时"):
		return []string{"空目录不含可回收的文件数据，整理它主要为了减少目录数量。"}
	case strings.Contains(kind, "日志"):
		return []string{"日志可能只在上一次运行时生成。先确认不再需要排查或回放记录。"}
	case strings.Contains(kind, "依赖"):
		return []string{"依赖可能需要联网重装。核对项目及锁文件是否在其他位置保存。"}
	case strings.Contains(kind, "凭据"), strings.Contains(kind, "隐藏"):
		return []string{"存在需保护的内容，先在原应用核对用途，不依据临时路径推断它可以重建。"}
	}
	return nil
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
	options := tempPerspectives(e.Purpose)
	if status != "" {
		out.Reason = status
		options = []string{"此项尚未确认空闲，先保留，任务结束后再核对。", "当前无法确认能否移动，优先检查相关程序和工作目录。", "先结束依赖此目录的任务，再刷新并确认其中是否有未保存的结果。"}
	}
	if e.Empty {
		options = append(options, "空目录也可能是仍在使用的工作位置，优先核对所属任务。")
	}
	if e.Size > 0 && e.Private < e.Size/2 {
		options = append(options, "独占空间不足目录占用的一半，按显示大小估算会高估收益。")
	}
	options = append(options, "先确认文件由哪个任务生成，修改时间不能证明已经闲置。", "临时存放的数据未必有备份，先核对来源与恢复成本。", "如需长期保留成果，请将其纳入项目归档，避免和临时数据混在一起。")
	brief := fmt.Sprintf("临时项，%s，%d 个文件，占用 %d MB，独占 %d MB，距最近修改 %d 天。", e.Purpose, e.Files, e.Size/1e6, e.Private/1e6, max(0, (time.Now().Unix()-e.Modified)/86400))
	if status != "" {
		brief += "未能确认空闲。"
	}
	if !e.Manual && !e.Eligible {
		out.Reason += " 受保护项目使用本次归类时的用量，不读取文件正文。"
	}
	out.AI = options[0]
	model := localmodel.Detect(a.home, a.store)
	if model.Python != "" {
		input := localmodel.Input{ID: randomID(), Brief: brief, Choices: options[:3]}
		child, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		var row localmodel.Output
		if model.Generate(child, []localmodel.Input{input}, func(o localmodel.Output) { row = o }) == nil && row.Kind == "ranked" && slices.Contains(input.Choices, row.Text) {
			out.AI, out.Method, out.Provider = row.Text, "ranked", "qwen"
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.organizer == nil || a.organizer.groups[q.ID] != g || ctx.Err() != nil {
		return itemAnalysis{}, staleGroup
	}
	return out, nil
}
