package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"kuri/internal/advice"
	"kuri/internal/localmodel"
	"kuri/internal/scan"
)

// This response is transient. Neither a new size nor a model ranking updates
// the scan, the user's selection, a review ticket or any cleanup policy.
type itemAnalysis struct {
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

func (a *app) analyzeItem(ctx context.Context, id string) (any, error) {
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
		// An engine target shares a host path with unrelated resources.
		// Requery the matching ID only; never enumerate that entire directory.
		if a.dockerLock.TryLock() {
			probe, stop := context.WithTimeout(ctx, 8*time.Second)
			matched := false
			dockerItems(probe, a.home, func(fresh advice.Item) {
				if fresh.ID == id {
					item = fresh
					matched = true
				}
			})
			stop()
			a.dockerLock.Unlock()
			if !matched {
				view.Warning = "本次未能取得对应容器资源的用量，沿用最近一次扫描。"
			}
		} else {
			view.Warning = "容器引擎正在刷新，沿用最近一次扫描。"
		}
		view.Reason = item.Reason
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
		item.Size, item.Private, item.Modified, item.Files = live.Size, live.Private, live.Modified, live.Files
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
		} else if err := a.checkActivity(ctx, item, root); err != nil {
			view.Active = err.Error()
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	view.Files, view.Size, view.Private, view.Modified = item.Files, item.Size, item.Private, item.Modified
	view.Purpose, view.Impact = classify(item)
	if item.Group == "docker" && strings.Contains(view.Purpose, "数据卷") {
		view.Impact = "即使没有容器引用，数据卷也可能保存唯一副本。请先核对所有者，并确认有可还原的备份。"
	}
	if item.Group == "worktree" {
		view.Warning += "占用为本次测量，分支和改动状态以上次扫描为准。"
	}
	backend := localmodel.Detect(a.home, a.store)
	category := anonymousPurpose(item)
	switch item.Path {
	case filepath.Join(a.home, ".cache/modelscope/models"):
		weights := filepath.Join(item.Path, localmodel.ModelDirectory, "snapshots/master/model.safetensors")
		if meta, err := scan.Metadata(weights); err == nil && !meta.Dir {
			category = "本机摘要模型权重"
			view.Purpose = "ModelScope 模型库，包含栗子离线摘要使用的 Qwen 权重"
			view.Impact = "移走这些权重可能导致栗子的离线总结和建议排序失效，恢复时需要还原权重或重新下载。"
			view.Warning += "点「手动移除」可按模型单独核对，保留栗子使用的权重。"
		}
	case filepath.Join(a.home, ".cache/codex-runtimes"):
		category = "工作区运行环境"
		view.Purpose = "Codex 工作区运行时，供本机开发任务调用"
		view.Impact = "移走后，依赖该运行时的任务可能无法启动，需要联网重新安装。"
	}
	req := analysisRequest(item, view, category, time.Now())
	view.AI, view.Provider, view.Method = req.Choices[0], "rules", "rules"
	if backend.Python != "" {
		child, cancel := context.WithTimeout(ctx, 20*time.Second)
		var result localmodel.Output
		err := backend.Generate(child, []localmodel.Input{req}, func(r localmodel.Output) { result = r })
		cancel()
		if err == nil && result.Kind == "ranked" && slices.Contains(req.Choices, result.Text) {
			view.AI, view.Provider, view.Method = result.Text, "qwen", "ranked"
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if view.Provider == "rules" {
		view.Warning += "本地模型未能完成分析，当前建议来自本机规则。"
	} else if category == "本机摘要模型权重" {
		view.Purpose = "ModelScope 模型库，栗子本次分析已使用其中的 Qwen 权重"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if now, ok := a.items[id]; !ok || now.Path != item.Path || revision != a.generation || a.busy || a.last.Scanning {
		return nil, staleAnalysis
	}
	return view, nil
}

// Build a closed menu entirely from product-owned literals. Snapshot text,
// paths, repo names, Git refs, process names and UI evidence never cross the
// local model boundary. A model may choose emphasis, never a new action.
func analysisRequest(item advice.Item, v itemAnalysis, category string, now time.Time) localmodel.Input {
	age := "修改时间未知"
	if v.Modified > 0 {
		age = fmt.Sprintf("最近修改距今 %d 天", max(int64(0), (now.Unix()-v.Modified)/86400))
	}
	state := "仅供人工核对"
	if v.Active != "" {
		state = "存在活动保护"
	} else if item.ManualAllowed {
		state = "建议保留，可单独核对"
	} else if item.Risk == "keep" || item.Profile == "blocked" {
		state = "受保护"
	}
	brief := fmt.Sprintf("%s，%s，占用 %d MB，独占 %d MB，%d 个文件，%s。", category, state, v.Size/1_000_000, v.Private/1_000_000, v.Files, age)
	if item.Group == "docker" {
		brief = fmt.Sprintf("%s，%s，用量 %d MB。", category, state, v.Size/1_000_000)
	}
	var percent float64
	if len(v.Parts) > 0 && v.Size > 0 {
		percent = 100 * float64(v.Parts[0].Size) / float64(v.Size)
		brief += fmt.Sprintf("最大子目录约占 %.0f%%。", percent)
	}
	if item.Group == "worktree" {
		brief += fmt.Sprintf("上次扫描有 %d 个改动和 %d 个未跟踪项，%d 个忽略项。", item.Changed, item.Untracked, item.Ignored)
	}
	choices := []string{"先确认来源和恢复方式，再按应用逐项核对。", "优先查看占用较大的内容，避免因目录体积大就整体移动。", "实际占用不代表可以回收的空间，应结合独占用量与重建成本判断。"}
	switch {
	case category == "本机摘要模型权重":
		choices = []string{"请保留离线总结所需的模型权重，优先核对其他版本。", "模型权重重新下载成本较高，离线使用时应先保留。", "先核对各版本的依赖关系，避免整库移动导致离线总结失效。"}
	case category == "工作区运行环境":
		choices = []string{"建议保留工作区运行环境，移走后可能需要重装。", "先确认哪些开发任务仍依赖运行环境，离线时优先保留。", "通过开发工具核对运行环境版本，避免影响任务启动。"}
	case v.Active != "":
		choices = []string{"当前目标受活动保护，请先保留，待工作结束后再核对。", "先确认相关任务已经结束，重新扫描后再考虑空间收益。", "即使独占空间较大，也应先保留受活动保护的内容。"}
	case item.Group == "docker" && strings.Contains(category, "缓存"):
		choices = []string{"先确认构建任务已结束，再核对哪些缓存仍被引用。", "构建缓存会在后续任务中重新生成，优先比较下载和编译成本。", "请通过容器引擎核对构建缓存，不要移动宿主磁盘。"}
	case item.Group == "docker" && strings.Contains(category, "镜像层"):
		choices = []string{"先核对镜像标签和回滚需要，避免失去离线版本。", "多个镜像可能共用底层数据，重点核对独占部分。", "镜像创建时间无法代表最后使用时间，请先确认引用。"}
	case item.Group == "docker":
		choices = []string{"请在容器引擎中核对引用和持久数据，保留宿主磁盘。", "先核对挂载关系和备份，未引用不代表没有重要数据。", "镜像层和数据卷共用宿主磁盘，不能把两种统计直接相加。"}
	case item.Group == "worktree":
		choices = []string{"先核对未提交改动和本地产物，保留尚未备份的工作。", "请对照任务用途和分支进度，目录同名不代表内容相同。", "优先检查本地产物能否再生成，不要把整个工作副本当成缓存。"}
	case item.Group == "deps" && filepath.Base(item.Path) != "node_modules":
		choices = []string{"先核对使用这些依赖的项目，避免影响其他构建。", "离线环境中恢复依赖成本较高，先确认能否获取原版本。", "优先使用工具自带的版本管理功能，避免整体移动共享数据。"}
	case item.Group == "deps":
		choices = []string{"先确认项目依赖能否按锁文件重新安装，离线环境优先保留。", "核对共享依赖和私有包来源，避免影响其他项目。", "手工修改的依赖可能无法重建，请先核对本地变更。"}
	case strings.Contains(category, "日志"):
		choices = []string{"日志无法重新生成，排查结束前请保留。", "先确认诊断记录是否仍需归档，避免丢失故障依据。", "优先在应用内设置日志保留周期，控制后续增长。"}
	case item.Group == "cache" && item.Action == "trash":
		choices = []string{"缓存可能很快再次生成，先衡量独占空间和重建时间。", "等相关任务结束后再核对，避免中断正在进行的工作。", "下次启动或构建可能变慢，近期频繁使用时优先保留。"}
	}
	if percent > 50 && v.Active == "" && item.Group != "docker" {
		choices[2] = fmt.Sprintf("最大子目录约占 %.0f%%，优先核对其用途和恢复成本，避免整目录移动。", percent)
	}
	return localmodel.Input{ID: "item", Brief: brief, Choices: choices}
}
