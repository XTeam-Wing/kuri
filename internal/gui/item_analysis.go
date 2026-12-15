package gui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"kuri/internal/advice"
	"kuri/internal/assessment"
	"kuri/internal/engine"
	"kuri/internal/provider"
	"kuri/internal/scan"
)

// This response is transient. Neither a new size nor a model ranking updates
// the scan, the user's selection, a review ticket or any cleanup policy.
type itemAnalysis struct {
	Owner    string        `json:"owner,omitempty"`
	Source   string        `json:"source,omitempty"`
	AI       string        `json:"ai"`
	Provider string        `json:"provider"`
	Method   string        `json:"method"`
	Purpose  string        `json:"purpose"`
	Impact   string        `json:"impact"`
	Reason   string        `json:"reason"`
	Active   string        `json:"active"`
	Warning  string        `json:"warning"`
	Parts    []advice.Part `json:"parts"`
	Files    int64         `json:"files"`
	Size     int64         `json:"size"`
	Private  int64         `json:"private"`
	Modified int64         `json:"modified"`
}

var staleAnalysis = errors.New("目标已变化或无法核对，请重新扫描")

func (a *app) analyzeTarget(ctx context.Context, q request) (any, error) {
	id := q.ID
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !a.reviewLock.TryLock() {
		return nil, errors.New("其他项目正在分析，请稍后重试")
	}
	defer a.reviewLock.Unlock()
	a.mu.Lock()
	item, ok := a.items[id]
	revision := a.generation
	busy := a.busy || a.last.Scanning
	a.mu.Unlock()
	if !ok || id == "" || item.ID != id {
		return nil, staleAnalysis
	}
	if busy {
		return nil, errors.New("请等待扫描或清理完成")
	}

	view := itemAnalysis{Reason: item.Reason, Active: item.Active, Parts: []advice.Part{}}
	if item.Group == "docker" {
		item, view.Warning = engine.Evidence(ctx, a.home, item)
		view.Reason, view.Owner, view.Source = item.Reason, item.Owner, item.Source
		if item.Path != filepath.Join(a.home, "Library/Application Support/Kiri/vm/data.img") {
			view.Warning += "引擎用量与宿主磁盘占用不可相加，独占空间和文件数未测量。"
		}
	} else {
		if item.Path == a.home {
			return nil, staleAnalysis
		}
		if meta, err := a.localEntry(item.Path); err != nil || !meta.Dir {
			return nil, staleAnalysis
		}
		info, err := os.Lstat(item.Path)
		if err != nil || !item.SameDirectory(info) {
			return nil, staleAnalysis
		}
		live, err := scan.Tree(ctx, item.Path, 1)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil || !live.Dir || live.Device != item.Device || live.Inode != item.Inode {
			return nil, staleAnalysis
		}
		if live.Errors > 0 {
			view.Warning += "部分内容无法读取，用量可能偏低。"
		}
		if live.Unknown > 0 {
			view.Warning += "部分数据块的独占情况未知。"
		}
		if live.Size != item.Size || live.Modified != item.Modified || live.Files != item.Files {
			view.Warning += "内容与上次扫描不同，以下用量已更新，操作前请重新扫描。"
		}
		item.Size, item.Private, item.Modified, item.Files, item.Unknown = live.Size, live.Private, live.Modified, live.Files, live.Unknown
		for _, child := range live.Children {
			if !child.Dir || child.Size <= 0 {
				continue
			}
			// Local UI only. Never interpolate names into model inputs.
			name := strings.Map(func(r rune) rune {
				if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
					return '�'
				}
				return r
			}, child.Name)
			view.Parts = append(view.Parts, advice.Part{Name: name, Size: child.Size, Private: child.Private})
			if len(view.Parts) == 6 {
				break
			}
		}
		root, rootErr := checkoutFor(a.home, item)
		if rootErr != nil {
			view.Warning += "无法确认项目根目录，请重新扫描。"
		} else if err := a.checkSession(ctx, item, root); err != nil {
			view.Active = err.Error()
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	view.Files, view.Size, view.Private, view.Modified = item.Files, item.Size, item.Private, item.Modified
	view.Purpose, view.Impact = classify(item)
	if item.Group == "docker" && item.Impact == "" && strings.Contains(view.Purpose, "数据卷") {
		view.Impact = "即使没有容器引用，数据卷也可能保存唯一副本。请先核对所有者，并确认有可还原的备份。"
	}
	if item.Group == "worktree" {
		view.Warning += "占用为本次测量，分支和改动状态以上次扫描为准。"
	}
	switch item.Path {
	case filepath.Join(a.home, ".cache/modelscope/models"):
		view.Purpose = "ModelScope 模型库，存放开发和训练任务下载的模型权重"
		view.Impact = "使用这些权重的项目可能需要重新下载。栗子无需任何本地模型。"
		view.Warning += "可按模型单独核对，每个模型目录包含其全部本地版本。"
	case filepath.Join(a.home, ".cache/codex-runtimes"):
		view.Purpose = "Codex 工作区运行时，供本机开发任务调用"
		view.Impact = "移走后，依赖该运行时的任务可能无法启动，需要联网重新安装。"
	}
	view.AI, view.Provider, view.Method = view.Impact, "rules", "rules"
	if view.Active != "" {
		view.AI = "先结束关联任务，再重新核对目录占用。"
	}
	if view.AI == "" {
		view.AI = "请先确认用途和恢复方式。"
	}
	if view.Active != "" {
		item.Active = view.Active
	}
	row := manualRow(item)
	if autoCache(item) && view.Active == "" {
		row.Kind = "cache"
	}
	view.explain(ctx, q, newAutoEvidence(row, item, assessment.Anonymize(item), time.Now()))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if now, ok := a.items[id]; !ok || now.Path != item.Path || revision != a.generation || a.busy || a.last.Scanning {
		return nil, staleAnalysis
	}
	return view, nil
}

// Rules always work without an API. Lack of an explicit provider must never
// fall through to a default paid service. A model cannot override local risk.
func (v *itemAnalysis) explain(ctx context.Context, q request, metric assessment.Evidence) {
	if q.Provider == "" {
		return
	}
	results, err := assessment.Assess(ctx, q.Config, q.Key, provider.NewClient(), []assessment.Evidence{metric})
	if err != nil {
		v.Warning += " AI 分析未完成，已保留规则说明。" + err.Error()
		return
	}
	v.AI, v.Provider, v.Method = results[0].Summary, q.Provider, "generated"
}
