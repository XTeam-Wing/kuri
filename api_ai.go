package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"kuri/internal/advice"
)

const preferenceFile = "api-preferences.json"

func knownProvider(id string) bool {
	for _, p := range providerPresets() {
		if p.ID == id {
			return true
		}
	}
	return false
}

func clearSummary(item *advice.Item) {
	item.AI, item.Provider, item.Method, item.AICache = "", "", "", ""
}

// Store only public routing choices. No API key is part of this type.
// Keep preset destinations in the app, never in the preferences file.
func preference(c providerConfig) (providerConfig, error) {
	if c == (providerConfig{}) {
		return c, nil
	}
	if c.Provider == "" {
		return providerConfig{}, errors.New("请先选择 API 服务")
	}
	cfg, err := normalizeProvider(c)
	if err != nil {
		return providerConfig{}, err
	}
	if cfg.Provider != "custom" {
		cfg.BaseURL = ""
		cfg.Protocol = ""
	}
	return cfg, nil
}

func (a *app) preferences() providerConfig {
	var c providerConfig
	readLocal(filepath.Join(a.store, preferenceFile), &c)
	clean, _ := preference(c)
	return clean
}

func (a *app) savePreferences(q request) error {
	if q.Key != "" || q.Name != "" || q.ID != "" || q.Path != "" || len(q.IDs) > 0 || q.Confirm != "" {
		return errors.New("偏好设置仅支持服务、模型、协议与地址")
	}
	c, err := preference(q.providerConfig)
	if err != nil {
		return err
	}
	if err = a.persist(preferenceFile, c); err != nil {
		return errors.New("无法保存 API 偏好设置")
	}
	return nil
}

func (a *app) testProvider(ctx context.Context, q request) error {
	if q.Provider == "" {
		return errors.New("请选择 API 服务")
	}
	if !a.reviewLock.TryLock() {
		return errors.New("请等待其他 AI 请求结束")
	}
	defer a.reviewLock.Unlock()
	// A connection test has no access to the inventory or user-provided prompt.
	_, err := q.complete(ctx, q.Key, cloudClient(), "这是连接测试。请仅回复两个汉字：收到。", 512)
	return err
}

// Rules always work without an API. Lack of an explicit provider must never
// fall through to a default paid service. A model cannot override local risk.
func (v *itemAnalysis) explain(ctx context.Context, q request, metric autoEvidence) {
	if q.Provider == "" {
		return
	}
	results, err := autoAssess(ctx, q.providerConfig, q.Key, cloudClient(), []autoEvidence{metric})
	if err != nil {
		v.Warning += " AI 分析未完成，已保留规则说明。" + err.Error()
		return
	}
	v.AI, v.Provider, v.Method = results[0].Summary, q.Provider, "generated"
}

// Use only fixed purpose labels. Even an unknown group name or project
// prefix must not become part of an outbound prompt.
func tempSignal(kind string, size, private, unknown int64) signal {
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
	s := signal{purpose, band(size), band(private)}
	if unknown != 0 {
		s.Exclusive = "未确定"
	}
	return s
}

func groupSignal(g groupSummary) signal {
	// Private on a group measures eligible members only. It does not describe
	// exclusive blocks across the entire group.
	if g.Area == "temp" {
		return tempSignal(g.Kind, g.Size, 0, 1)
	}
	purpose := "项目目录"
	if g.Kind == "仓库工作树" {
		purpose = "项目工作副本"
	}
	return signal{purpose, band(g.Size), "未确定"}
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
	text, err := reviewOne(ctx, groupSignal(info), q.providerConfig, q.Key, cloudClient())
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
