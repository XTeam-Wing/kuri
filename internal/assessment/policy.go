package assessment

import (
	"regexp"
	"slices"
	"strings"
)

const (
	BatchHour   = "多项，修改时间相隔一小时以内"
	BatchDay    = "多项，修改时间相隔一天以内"
	BatchSpread = "多项，修改时间分散"

	rebuild       = "可重新生成，首次加载或编译会变慢"
	downloadAgain = "缓存可重新下载，离线使用可能受限"
	reviewOnly    = "可能含唯一成果，恢复条件待核实"
	reinstall     = "可能需要重新安装或获取原始版本"
	persistent    = "持久数据或本地修改，需先核实备份"
	inScope       = "本机候选"
)

var (
	batchBands        = []string{"", BatchHour, BatchDay, BatchSpread}
	attributionBands  = []string{"", "项目标签", "卷名前缀推测", "归属不明"}
	referenceBands    = []string{"", "统计时无引用", "统计时有引用", "引用未知"}
	modificationBands = []string{"时间未知", "不足一天", "一至六天", "七至二十九天", "三十至八十九天", "至少九十天"}
	countBands        = []string{"", "单个文件", "二至九个", "十至九十九个", "一百至九百九十九个", "至少一千个"}
	spaceBands        = []string{"独占未知", "无独占", "多数共享", "至少一半独占", "全部独占"}
	scopeBands        = []string{inScope, "关联会话受保护", "仅供核对"}
	versionBands      = []string{"", "工作树状态未核实", "工作树有本地改动", "工作树通过整树预检", "已忽略的单项产物", "产物已忽略但工作树有改动"}
	originBands       = []string{"编译工具链", "包管理工具", "浏览器", "智能开发工具", "桌面应用", "容器引擎", "项目依赖", "临时工作区", "其他开发工具"}
	fileBands         = []string{"目录", "混合临时项", "临时缓存", "编译中间文件", "工作树目录", "容器资源", "依赖目录", "其他产物", "日志", "逐行测试记录", "下载分片", "压缩归档", "系统安装包", "依赖安装包", "标准格式安装包", "工具缓存库"}
	// Same closed task categories as Purpose. Never interpolate a
	// user-supplied title or branch, including Chinese-only identifiers.
	worktreeLabel = regexp.MustCompile(`^(项目开发|任务不明的项目|前端界面开发|文档编写|评测分析|软件测试|构建交付|数据处理|性能优化|服务端开发|问题排查|代码重构)工作副本(及本地调试产物|及软件依赖|及构建产物|及测试文件|及说明文档|及静态资源|及运行日志)?$`)
)

// The cost table doubles as the allowlist for the original purpose label.
// New labels must be explicitly classified before they can leave the app.
func recoveryFor(p string) string {
	switch p {
	case "编译器构建中间产物缓存", "集成开发环境构建与索引", "代码静态检查缓存", "源代码导入路径索引",
		"开发工具代码补全索引", "开发工具项目索引", "软件包目录索引", "智能助手工具索引",
		"应用代码编译缓存", "应用打包工具缓存", "图形渲染与着色器缓存", "应用启动加速缓存",
		"应用本地缓存", "智能工具本地缓存", "临时构建产物", "应用临时缓存":
		return rebuild
	case "应用更新安装包缓存", "浏览器扩展安装包缓存", "应用组件安装包缓存", "原生模块编译头文件",
		"预编译依赖包缓存", "自动化浏览器资源缓存", "浏览器网页资源缓存", "桌面应用界面资源缓存",
		"离线检查规则库缓存", "临时运行工具的依赖缓存", "终端工具下载缓存", "开发工具安装包缓存",
		"软件包下载缓存", "工作树工具缓存":
		return downloadAgain
	case "开发工具运行环境", "本地模型与权重", "项目本地软件依赖", "开发模块源码与工具链",
		"自动化测试浏览器运行环境", "跨项目共享软件包存储", "共享依赖与工具运行环境", "开发环境依赖",
		"临时开发依赖", "应用更新解压暂存目录", "临时安装包与下载文件", "工作树安装包":
		return reinstall
	case "容器构建中间数据卷", "容器镜像仓库数据卷", "容器持久化数据卷", "容器运行环境虚拟磁盘",
		"容器镜像层", "容器文件变更层", "容器镜像构建缓存", "容器运行环境数据",
		"临时项目工作副本":
		return persistent
	case "项目工作目录标记", "应用诊断日志", "本地应用数据", "工作树测试记录",
		"工作树调试日志", "工作树下载分片", "工作树压缩包", "工作树本地产物",
		"用途待核实的临时资料", "空临时目录", "界面验收与截图资料", "网页开发与调试文件",
		"程序临时日志", "开发测试脚本", "临时测试产物":
		return reviewOnly
	}
	if worktreeLabel.MatchString(p) {
		return persistent
	}
	return ""
}

func (e Evidence) Valid() bool {
	if !slices.Contains(batchBands, e.Batch) || !slices.Contains(attributionBands, e.Attribution) || !slices.Contains(referenceBands, e.Reference) || e.Created != "" && !slices.Contains(modificationBands, e.Created) {
		return false
	}
	if e.Recovery == "" || e.Recovery != recoveryFor(e.Purpose) {
		return false
	}
	for _, v := range []string{e.Allocated, e.Exclusive} {
		switch v {
		case "零", "不足10MB", "10至100MB", "100MB至1GB", "1至10GB", "至少10GB", "未确定":
		default:
			return false
		}
	}
	return (slices.Contains(originBands, e.Origin) || worktreeLabel.MatchString(strings.TrimPrefix(e.Origin, "智能开发工具·"))) &&
		slices.Contains(countBands, e.Files) && slices.Contains(modificationBands, e.Age) && slices.Contains(spaceBands, e.Share) &&
		slices.Contains(scopeBands, e.Scope) && slices.Contains(versionBands, e.Git) && slices.Contains(fileBands, e.FileType)
}

// Only preserve an existing, locally verified recommendation. Age describes
// the latest modification, never the last time a file was read.
func (e Evidence) CanRecommend() bool {
	if !e.Valid() || e.Scope != inScope || e.Age == modificationBands[0] ||
		!slices.Contains(spaceBands[2:], e.Share) || e.Exclusive == "零" || e.Exclusive == "未确定" {
		return false
	}
	old := slices.Contains(modificationBands[3:], e.Age)
	// A compiler cache is continuously touched. Its latest write should
	// not exclude the entire tool-generated cache from a reviewed cleanup.
	if e.FileType == "目录" && e.Git == "" && e.Purpose == "编译器构建中间产物缓存" && e.Origin == "编译工具链" &&
		(e.Exclusive == "1至10GB" || e.Exclusive == "至少10GB") {
		return true
	}
	if e.FileType == "目录" && e.Git == "" && (e.Purpose == "软件包下载缓存" || e.Purpose == "图形渲染与着色器缓存" || e.Purpose == "应用代码编译缓存") {
		return true
	}
	if !old {
		return false
	}
	if (e.Git == versionBands[4] || e.Git == versionBands[5]) && (e.Batch == BatchHour || e.Batch == BatchDay) {
		if e.FileType == "下载分片" && e.Purpose == "工作树下载分片" {
			return true
		}
		if e.FileType == "标准格式安装包" && e.Purpose == "工作树安装包" {
			return true
		}
	}
	if e.Recovery != rebuild && e.Recovery != downloadAgain {
		return false
	}
	switch e.FileType {
	case "工具缓存库":
		return e.Purpose == "工作树工具缓存" && e.Git == versionBands[4]
	case "临时缓存":
		return e.Purpose == "应用临时缓存"
	case "编译中间文件":
		return e.Purpose == "临时构建产物"
	case "目录":
		return e.Git == "" && e.Purpose != "工作树工具缓存"
	}
	return false
}
