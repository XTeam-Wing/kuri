package gui

import (
	"context"
	"errors"
	"strings"

	"kuri/internal/assessment"
	"kuri/internal/provider"
)

// Use only fixed purpose labels. Even an unknown group name or project
// prefix must not become part of an outbound prompt.
func tempSignal(kind string, size, private, unknown int64) assessment.Signal {
	purpose := "用途待核实的临时资料"
	switch {
	case strings.Contains(kind, "空目录") || strings.Contains(kind, "空临时"):
		purpose = "空临时目录"
	case strings.Contains(kind, "截图") || strings.Contains(kind, "验收"):
		purpose = "界面验收与截图资料"
	case strings.Contains(kind, "网页"):
		purpose = "网页开发与调试文件"
	case strings.Contains(kind, "日志"):
		purpose = "程序临时日志"
	case strings.Contains(kind, "下载"):
		purpose = "临时安装包与下载文件"
	case strings.Contains(kind, "仓库"):
		purpose = "临时项目工作副本"
	case strings.Contains(kind, "依赖"):
		purpose = "临时开发依赖"
	case strings.Contains(kind, "脚本"):
		purpose = "开发测试脚本"
	case strings.Contains(kind, "测试"):
		purpose = "临时测试产物"
	case strings.Contains(kind, "构建") || strings.Contains(kind, "编译"):
		purpose = "临时构建产物"
	case strings.Contains(kind, "缓存"):
		purpose = "应用临时缓存"
	}
	s := assessment.Signal{Purpose: purpose, Allocated: assessment.Band(size), Exclusive: assessment.Band(private)}
	if unknown != 0 {
		s.Exclusive = "未确定"
	}
	return s
}

func groupSignal(g groupSummary) assessment.Signal {
	// Private on a group measures eligible members only. It does not describe
	// exclusive blocks across the entire group.
	if g.Area == "temp" {
		return tempSignal(g.Kind, g.Size, 0, 1)
	}
	purpose := "项目目录"
	if g.Kind == "仓库工作树" {
		purpose = "项目工作副本"
	}
	return assessment.Signal{Purpose: purpose, Allocated: assessment.Band(g.Size), Exclusive: "未确定"}
}

func (a *app) groupInsight(ctx context.Context, q request) (groupSummary, error) {
	if !a.reviewLock.TryLock() {
		return groupSummary{}, errors.New("请等待其他 AI 请求结束")
	}
	defer a.reviewLock.Unlock()
	a.mu.Lock()
	o := a.organizer
	if o == nil || o.groups[q.ID] == nil || a.busy || a.last.Scanning || q.Provider == "" {
		a.mu.Unlock()
		return groupSummary{}, staleGroup
	}
	g := o.groups[q.ID]
	info := g.groupSummary
	a.mu.Unlock()
	text, err := assessment.Review(ctx, groupSignal(info), q.Config, q.Key, provider.NewClient())
	if err != nil {
		return groupSummary{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.organizer != o || o.groups[q.ID] != g || ctx.Err() != nil {
		return groupSummary{}, staleGroup
	}
	info.AI, info.Provider, info.Method = text, q.Provider, "generated"
	g.groupSummary = info
	for i, v := range o.state.Groups {
		if v.ID == q.ID {
			o.state.Groups[i] = info
			break
		}
	}
	return info, nil
}
