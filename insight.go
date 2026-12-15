package main

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"kuri/internal/activity"
	"kuri/internal/advice"
)

func classify(item advice.Item) (string, string) {
	name := item.Name
	has := func(value string) bool { return strings.Contains(name, value) }
	switch {
	case item.Group == "worktree":
		if item.Branch == "" && item.Size == 0 {
			return "Codex 保留的空工作目录", "没有可回收的数据块，无需处理"
		}
		purpose := item.Context.Purpose
		if purpose == "" || purpose == "用途待确认" {
			purpose = "未能确认任务用途"
		}
		switch {
		case item.Changed+item.Untracked > 0:
			return purpose, "存在未提交的修改或未跟踪文件，移动会中断开发"
		case item.Risk == "keep":
			return purpose, "未满足安全移动条件，应保留当前工作副本"
		default:
			return purpose, "移动会改变项目路径，未纳入版本管理的文件需单独核对"
		}
	case item.Group == "docker":
		switch {
		case has("buildkit-state"):
			return "容器构建状态和中间层", "可能有未导出的构建成果，先核对所属构建器"
		case has("registry-data"):
			return "本地镜像仓库制品", "可能是镜像的唯一副本，保留并检查备份"
		case has("磁盘"):
			return "Kiri 容器运行环境的虚拟磁盘", "包含镜像和持久卷，直接移除会破坏整个环境"
		case has("卷"):
			return "容器持久化数据卷", "未挂载的卷也可能保存数据库，先核对所有者"
		case has("镜像"):
			return "本地容器镜像层", "离线运行和回滚可能需要这些镜像"
		case has("写入层"):
			return "容器运行时产生的本地改动", "可能含未保存到镜像中的文件"
		default:
			return "容器镜像的构建缓存", "后续构建可能需要重新下载依赖"
		}
	case filepath.Base(item.Path) == "node_modules":
		purpose := "项目 JavaScript 依赖"
		if item.Context.Purpose != "" && item.Context.Purpose != "用途待确认" {
			purpose = item.Context.Purpose + "的项目依赖"
		}
		return purpose, "构建或启动前需按锁文件重装，手动修改的依赖可能丢失"
	case has("Go 构建"):
		return "Go 编译器复用的中间产物", "不影响源码，下一次编译需要重新构建"
	case has("Go 模块"):
		return "下载的 Go 依赖源码和工具链", "离线或无私有仓库权限时可能无法恢复"
	case has("pnpm 共享"):
		return "多个项目复用的依赖包存储", "直接移动可能破坏其他项目的链接"
	case has("Trivy"):
		return "Trivy 离线检查数据库", "下次使用前需要重新下载数据库，可能影响复现"
	case has("npx"):
		return "临时运行的 Node 工具及依赖", "运行中的工具可能失效，下次使用需要重装"
	case has("日志"):
		return "本机应用诊断记录", "移除后可能无法还原故障现场"
	case has("运行时"):
		return "工具共享的执行环境", "移除可能导致项目或智能体无法运行"
	case has("模型"):
		return "本机离线模型和权重", "可能包含本地版本，需重新下载或从备份恢复"
	case has("更新") || has("待安装"):
		return "程序更新使用的暂存包", "更新期间移动会影响安装，之后可能需要重新下载"
	case has("索引") || has("语言服务") || has("静态检查"):
		return "开发工具生成的代码索引", "首次打开项目时会重新索引，补全可能暂时变慢"
	case has("代码缓存") || has("编译缓存"):
		return "应用启动时复用的已编译代码", "下次打开会重新编译，首次启动可能变慢"
	case has("图形缓存") || has("渲染缓存") || has("WebGPU"):
		return "图形加速与着色器缓存", "首次渲染时需要重新生成"
	case has("资源缓存"):
		return "应用界面使用的页面和静态资源", "界面可能需要重新联网加载"
	case has("安装包") || has("下载") || has("预编译包"):
		return name, "离线时可能无法重新获取安装包"
	case has("DataGrip"):
		return name, "重新打开项目会触发索引重建"
	case has("浏览器"):
		return "自动化测试依赖的浏览器环境", "移除后原有测试可能无法运行"
	case item.Action == "reveal":
		return name, "可能仍被本地应用引用，移走后功能会受影响"
	case item.Group == "ai":
		return name, "重新启动时可能需要下载或生成数据"
	default:
		return name, "再次使用时需要重新下载或构建"
	}
}

func annotate(item advice.Item, activityState *activity.Snapshot, now time.Time) advice.Item {
	item.Purpose, item.Impact = classify(item)
	item.Source = "目录类型"
	if item.Group == "docker" {
		item.Source = "容器引擎"
	}
	if item.Context.Source != "" {
		item.Source = item.Context.Source
	}
	if item.Group == "worktree" && item.Context.Commit == "" {
		item.Source = "目录结构"
	}
	item.Active = ""
	if item.Action == "trash" || item.Group == "worktree" {
		item.Active = activityState.Reason(item.Path)
		if reason := item.Context.Protection(now); reason != "" {
			item.Active = reason
		}
	}
	item.Profile = "manual"
	switch {
	case item.Active != "", item.Risk == "keep":
		item.Profile = "blocked"
	case item.Action != "trash", item.Private == 0, item.Unknown != 0:
	case item.Risk == "low":
		item.Profile = "safe"
	case item.Group == "deps" && item.Modified > now.Add(-7*24*time.Hour).Unix():
	case item.Group == "deps" && item.Private < 10_000_000:
	case item.Group == "cache" || item.Group == "deps" || item.Group == "ai":
		item.Profile = "deep"
	}
	item.Fingerprint = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{"v4", item.Group, modelBrief(item), item.Risk, item.Active, item.Context.Commit, item.Branch}, "\x00"))))
	return item
}

// A vocabulary change may make a branch label less descriptive. Preserve the
// local display hint for the same checkout only. Never carry over permissions,
// thread activity, provider results or names from a different task.
func retainSpecificHint(item *advice.Item, prev advice.Item) {
	if item.Group != "worktree" || item.ID != prev.ID || item.Path != prev.Path || item.Inode == 0 ||
		item.Inode != prev.Inode || item.Device != prev.Device || item.Branch != prev.Branch ||
		item.Context.Commit == "" || item.Context.Commit != prev.Context.Commit ||
		item.Context.Threads != prev.Context.Threads || item.Context.LastActive != prev.Context.LastActive {
		return
	}
	old := prev.Context
	if (old.Source != "Git 分支名推断" && old.Source != "之前的分支名推断") ||
		old.Purpose == "" || old.Purpose == "用途待确认" || strings.HasPrefix(item.Context.Source, "Codex") ||
		old.Purpose == item.Context.Purpose {
		return
	}
	if item.Context.Purpose == "用途待确认" || item.Context.Source == "Git 最近提交参考" ||
		(strings.Contains(item.Context.Source, "推断") && len(old.Purpose) > len(item.Context.Purpose)) {
		item.Context.Purpose, item.Context.Source = old.Purpose, "之前的分支名推断"
	}
}

func modelBrief(item advice.Item) string {
	purpose := item.Purpose
	if (item.Group == "worktree" || item.Group == "deps") && (strings.Contains(item.Source, "推断") || strings.Contains(item.Source, "参考")) {
		purpose = "推测用于" + purpose
	}
	content := map[string]string{"ai": "本地应用数据", "cache": "本地应用缓存", "worktree": "项目工作副本", "deps": "项目开发环境", "docker": "容器资源"}[item.Group]
	if item.Files > 0 && item.Group != "worktree" {
		content = fmt.Sprintf("%d 个文件", item.Files)
	}
	if item.Group == "worktree" {
		switch {
		case item.Size == 0:
			content = "空目录标记"
		case strings.HasPrefix(item.Parts[0].Name, ".local"):
			content = "项目代码与本地调试产物"
		case strings.Contains(item.Parts[0].Name, "主要为依赖") || item.Parts[0].Name == "node_modules":
			content = "项目源码和大量依赖包"
		}
	}
	if filepath.Base(item.Path) == "node_modules" {
		content = "项目依赖包"
	}
	impact := item.Impact
	if item.Active != "" {
		impact = "尚未确认空闲，移动可能影响当前工作"
	}
	return "用途：" + purpose + "，内容：" + content + "，影响：" + strings.TrimSuffix(impact, "。") + "。"
}
