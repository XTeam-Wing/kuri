package assessment

import (
	"strings"

	"kuri/internal/advice"
	"kuri/internal/engine"
)

type Signal struct {
	Purpose   string `json:"用途"`
	Allocated string `json:"占用"`
	Exclusive string `json:"独占"`
}

func Band(bytes int64) string {
	switch {
	case bytes <= 0:
		return "零"
	case bytes < 10_000_000:
		return "不足10MB"
	case bytes < 100_000_000:
		return "10至100MB"
	case bytes < 1_000_000_000:
		return "100MB至1GB"
	case bytes < 10_000_000_000:
		return "1至10GB"
	default:
		return "至少10GB"
	}
}

func Anonymize(item advice.Item) Signal {
	s := Signal{Purpose(item), Band(item.Size), Band(item.Private)}
	if item.Unknown > 0 || item.Group == "docker" {
		s.Exclusive = "未确定"
	}
	return s
}

// Inputs are match keys only. Every output is a literal or a composition of
// fixed literals. Never return a name, purpose, part, or substring of one.
func Purpose(item advice.Item) string {
	has := func(text string, words ...string) bool {
		for _, word := range words {
			if strings.Contains(text, word) {
				return true
			}
		}
		return false
	}
	name := strings.ToLower(item.Name)
	switch item.Group {
	case "worktree":
		task := strings.ToLower(strings.TrimSpace(item.Purpose))
		if task == "" {
			task = strings.ToLower(strings.TrimSpace(item.Context.Purpose))
		}
		direction := "项目开发"
		switch {
		case has(task, "空工作目录", "空目录标记"):
			return "项目工作目录标记"
		case task == "", has(task, "不明", "用途未知", "未能确认", "待确认", "用途未确认", "未确认用途"):
			direction = "任务不明的项目"
		case has(task, "前端", "界面", "页面", "布局", "交互", "样式", "视觉", "主题", "frontend"):
			direction = "前端界面开发"
		case has(task, "文档", "指南", "说明书", "手册"):
			direction = "文档编写"
		case has(task, "评测", "评估", "基准"):
			direction = "评测分析"
		case has(task, "测试", "验收", "回归", "联调"):
			direction = "软件测试"
		case has(task, "发布", "部署", "打包", "交付", "流水线"):
			direction = "构建交付"
		case has(task, "数据库", "数据同步", "数据处理", "导入", "导出", "报表"):
			direction = "数据处理"
		case has(task, "性能", "并发", "耗时", "扩容"):
			direction = "性能优化"
		case has(task, "后端", "服务端", "接口", "服务开发", "backend"):
			direction = "服务端开发"
		case has(task, "排查", "修复", "故障", "调试"):
			direction = "问题排查"
		case has(task, "重构", "架构", "迁移"):
			direction = "代码重构"
		}
		contents := ""
		part := strings.ToLower(item.Parts[0].Name)
		switch {
		case part == ".local", strings.HasPrefix(part, ".local（"), strings.HasPrefix(part, ".local/"):
			contents = "及本地调试产物"
		case part == "node_modules", part == "vendor", has(part, "主要为依赖"):
			contents = "及软件依赖"
		case part == "dist", part == "bin", part == "build", part == "outputs":
			contents = "及构建产物"
		case part == "test", part == "tests":
			contents = "及测试文件"
		case part == "docs":
			contents = "及说明文档"
		case part == "assets", part == "design":
			contents = "及静态资源"
		case part == "logs":
			contents = "及运行日志"
		}
		return direction + "工作副本" + contents

	case "docker":
		if label := engine.VolumePurpose(item); label != "" {
			return label
		}
		// A custom volume name may contain words like "镜像". Classify
		// volumes before interpreting arbitrary words in their suffixes.
		switch {
		case has(name, "挂载卷", "数据卷", "的卷", "持久卷", "buildkit-state", "registry-data"):
			switch {
			case has(name, "buildkit-state"):
				return "容器构建中间数据卷"
			case has(name, "registry-data"):
				return "容器镜像仓库数据卷"
			}
			return "容器持久化数据卷"
		case has(name, "虚拟磁盘", "宿主磁盘"):
			return "容器运行环境虚拟磁盘"
		case has(name, "镜像"):
			return "容器镜像层"
		case has(name, "写入层"):
			return "容器文件变更层"
		case has(name, "构建缓存"):
			return "容器镜像构建缓存"
		}
		return "容器运行环境数据"

	case "deps":
		switch {
		case strings.HasSuffix(name, "node_modules"), has(item.Purpose, "项目 JavaScript 依赖", "项目依赖"):
			return "项目本地软件依赖"
		case has(name, "模块与工具链"):
			return "开发模块源码与编译工具链"
		case has(name, "浏览器"):
			return "自动化测试浏览器运行环境"
		case has(name, "共享存储", "包存储"):
			return "跨项目共享软件包存储"
		case has(name, "包与工具缓存"):
			return "共享依赖与工具运行环境"
		}
		return "开发环境依赖"

	case "ai", "cache":
		switch {
		case has(name, "模型"):
			return "本地模型与权重"
		case has(name, "诊断日志"):
			return "应用诊断日志"
		case has(name, "运行时"):
			return "开发工具运行环境"
		case has(name, "更新下载", "更新包", "更新安装包"):
			return "应用更新安装包缓存"
		case has(name, "更新暂存", "待安装应用"):
			return "应用更新解压暂存目录"
		case has(name, "扩展安装包"):
			return "浏览器扩展安装包缓存"
		case has(name, "组件安装包"):
			return "应用组件安装包缓存"
		case has(name, "go 构建缓存"), item.Purpose == "Go 编译器复用的中间产物":
			return "编译器构建中间产物缓存"
		case has(name, "构建与索引"):
			return "集成开发环境构建与索引"
		case has(name, "静态检查"):
			return "代码静态检查缓存"
		case has(name, "导入路径索引", "导入索引"):
			return "源代码导入路径索引"
		case has(name, "语言服务", "补全索引"):
			return "开发工具代码补全索引"
		case has(name, "文件索引", "项目缓存"):
			return "开发工具项目索引"
		case has(name, "软件包索引"):
			return "软件包目录索引"
		case has(name, "工具目录索引"):
			return "智能助手工具索引"
		case has(name, "编译头文件"):
			return "原生模块编译头文件"
		case has(name, "预编译包"):
			return "预编译依赖包缓存"
		case has(name, "编译缓存", "代码缓存"):
			return "应用代码编译缓存"
		case has(name, "打包工具"):
			return "应用打包工具缓存"
		case has(name, "图形缓存", "渲染缓存", "webgpu"):
			return "图形渲染与着色器缓存"
		case has(name, "无头浏览器"):
			return "自动化浏览器资源缓存"
		case has(name, "资源缓存") && has(name, "chrome", "edge", "firefox", "brave", "浏览器"):
			return "浏览器网页资源缓存"
		case has(name, "资源缓存"):
			return "桌面应用界面资源缓存"
		case has(name, "数据库缓存"):
			return "离线检查规则库缓存"
		case has(name, "临时安装包", "临时运行缓存"):
			return "临时运行工具的依赖缓存"
		case has(name, "命令行下载缓存"):
			return "终端工具下载缓存"
		case has(name, "启动缓存"):
			return "应用启动加速缓存"
		case has(name, "安装包缓存"):
			return "开发工具安装包缓存"
		case has(name, "下载缓存", "包缓存"):
			return "软件包下载缓存"
		case item.Group == "ai":
			return "智能工具本地缓存"
		}
		return "应用本地缓存"
	default:
		return "本地应用数据"
	}
}
