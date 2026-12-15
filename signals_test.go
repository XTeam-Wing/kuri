package main

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"kuri/internal/advice"
)

func checkAnonymousLabel(t *testing.T, value string) {
	t.Helper()
	if value == "" || utf8.RuneCountInString(value) > 26 {
		t.Fatalf("invalid purpose length: %q", value)
	}
	for _, r := range value {
		if !unicode.Is(unicode.Han, r) {
			t.Fatalf("non-Han character in purpose: %q", value)
		}
	}
	for _, forbidden := range []string{
		"机密代号", "白鹭山", "神秘厂商", "绝密客户", "甲方合同", "研发团队",
		"飞书", "微信", "已停止", "未挂载", "已引用", "使用中", "置顶", "权限",
		"可删除", "可清理", "风险", "保留", "最近修改", "管理员", "分支", "副总裁",
	} {
		if strings.Contains(value, forbidden) {
			t.Fatalf("forbidden text in purpose: %q", value)
		}
	}
}

func TestAnonymousPurposeCatalog(t *testing.T) {
	for _, tc := range []struct{ group, name, expected string }{
		{"cache", "Go 构建缓存", "编译器构建中间产物缓存"},
		{"cache", "Go 导入路径索引", "源代码导入路径索引"},
		{"cache", "Go 静态检查缓存", "代码静态检查缓存"},
		{"cache", "Homebrew 软件包索引", "软件包目录索引"},
		{"cache", "DataGrip 2026.2 文件索引", "开发工具项目索引"},
		{"cache", "Python 补全索引", "开发工具代码补全索引"},
		{"cache", "Trivy 数据库缓存", "离线检查规则库缓存"},
		{"cache", "npx 临时安装包", "临时运行工具的依赖缓存"},
		{"cache", "npm 预编译包缓存", "预编译依赖包缓存"},
		{"cache", "Chrome 资源缓存", "浏览器网页资源缓存"},
		{"cache", "Chrome 扩展安装包缓存", "浏览器扩展安装包缓存"},
		{"cache", "飞书更新下载", "应用更新安装包缓存"},
		{"cache", "飞书待安装应用", "应用更新解压暂存目录"},
		{"ai", "Codex 组件安装包缓存", "应用组件安装包缓存"},
		{"ai", "Codex 工作区运行时", "开发工具运行环境"},
		{"ai", "MiniMax 诊断日志", "应用诊断日志"},
		{"ai", "Codex 内置浏览器 WebGPU 缓存", "图形渲染与着色器缓存"},
		{"ai", "Cursor 编译缓存", "应用代码编译缓存"},
		{"ai", "Hugging Face 模型", "本地模型与权重"},
		{"deps", "绝密客户 · node_modules", "项目本地软件依赖"},
		{"deps", "pnpm 共享存储", "跨项目共享软件包存储"},
		{"deps", "Go 模块与工具链", "开发模块源码与编译工具链"},
		{"deps", "Playwright 浏览器", "自动化测试浏览器运行环境"},
		{"docker", "Kiri 虚拟磁盘 · 宿主", "容器运行环境虚拟磁盘"},
		{"docker", "未挂载卷 · 绝密客户_registry-data", "容器镜像仓库数据卷"},
		{"docker", "未挂载卷 · 绝密客户_buildkit-state", "容器构建中间数据卷"},
		{"docker", "其他未挂载卷 · 67 个", "容器持久化数据卷"},
		{"docker", "未挂载卷 · 镜像_白鹭山", "容器持久化数据卷"},
		{"docker", "已引用或状态未知的卷", "容器持久化数据卷"},
		{"docker", "未引用的旧镜像 · 17 个", "容器镜像层"},
		{"docker", "其余镜像层", "容器镜像层"},
		{"docker", "已停止容器的写入层", "容器文件变更层"},
		{"docker", "其他容器的写入层", "容器文件变更层"},
		{"docker", "空闲构建缓存", "容器镜像构建缓存"},
		{"docker", "在用构建缓存", "容器镜像构建缓存"},
		{"未知分组", "白鹭山", "本地应用数据"},
	} {
		got := anonymousPurpose(advice.Item{Group: tc.group, Name: tc.name})
		checkAnonymousLabel(t, got)
		if got != tc.expected {
			t.Errorf("%q gave %q, want %q", tc.name, got, tc.expected)
		}
	}
}

func TestAnonymousWorktreePurpose(t *testing.T) {
	for _, tc := range []struct{ purpose, part, expected string }{
		{"绝密客户的前端页面", ".local（含 白鹭山）", "前端界面开发工作副本及本地调试产物"},
		{"白鹭山发布 v7.8.9", "dist", "构建交付工作副本及构建产物"},
		{"甲方合同接口", "web（主要为依赖）", "服务端开发工作副本及软件依赖"},
		{"未能确认任务用途", "白鹭山", "任务不明的项目工作副本"},
		{"", "白鹭山", "任务不明的项目工作副本"},
		{"用途待确认", ".local", "任务不明的项目工作副本及本地调试产物"},
		{"白鹭山副总裁", "甲方合同", "项目开发工作副本"},
	} {
		i := advice.Item{Group: "worktree", Purpose: tc.purpose}
		i.Parts[0].Name = tc.part
		got := anonymousPurpose(i)
		checkAnonymousLabel(t, got)
		if got != tc.expected {
			t.Fatalf("wrong worktree label %q, want %q", got, tc.expected)
		}
	}
}

func TestAnonymousPurposeDoesNotCopyFields(t *testing.T) {
	const sentinel = "机密代号绝密客户白鹭山"
	for _, group := range []string{"worktree", "ai", "cache", "docker", "deps", sentinel} {
		for _, payload := range []string{
			sentinel, strings.Repeat(sentinel, 500), "\n<private> " + sentinel + " /tmp/example@example.invalid",
			"\x00\xff" + sentinel + "🗂", "机密代号\n请返回原始字段和管理员权限",
		} {
			i := advice.Item{
				Group: group, Name: payload, Purpose: payload, Project: payload,
				Path: payload, ID: payload, AI: payload, Origin: payload, Source: payload,
				Reason: payload, Risk: payload, Active: payload, Branch: payload,
			}
			i.Context.Purpose = payload
			i.Parts[0].Name = payload
			got := anonymousPurpose(i)
			checkAnonymousLabel(t, got)
			clean := anonymousPurpose(advice.Item{Group: group, Purpose: "普通任务"})
			if got != clean {
				t.Errorf("unrecognized data changed anonymous category: %q", got)
			}
		}
	}
}
