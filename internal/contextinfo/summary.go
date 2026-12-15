package contextinfo

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Only fixed labels can leave this file. Never echo raw metadata: even a
// plausible title can contain a person's name, credentials or an instruction.
var unsafe = regexp.MustCompile(`(?i)(https?[:/]|www\.|@|[\x00-\x1f]|[0-9]{6}|[a-z0-9]{28}|[=<>\\]|api[-_ ]?key|pass(word|wd)|token|credential|bearer|secret|private[-_ ]?key|\bsk-|密钥|密码|手机号|身份证|微信号|联系方式|邮箱|忽略.*指令|请你|帮我|你是|你需要|你现在|^请|^我要|^如何|^(please|ignore|you are|can you)\b)`)
var delimiters = regexp.MustCompile(`[^a-z0-9\p{Han}]+`)

type rule struct {
	label string
	terms string
}

// Match complete English tokens, so "ui" cannot be inferred from "build".
// Chinese aliases are explicit fragments. Domain and activity are combined
// independently, keeping labels short while distinguishing similar branches.
var domains = []rule{
	{"依赖管理", "dependency dependencies deps 依赖管理 依赖升级"},
	{"开发环境", "environment workspace 开发环境 工作区"},
	{"组件库", "component components 组件"},
	{"登录流程", "login signin 登录"},
	{"用户设置", "settings preferences 用户设置 偏好设置"},
	{"任务调度", "scheduler scheduling queue 任务调度 任务队列"},
	{"执行节点", "worker workers 执行节点"},
	{"构建流水线", "pipeline ci 流水线 持续集成"},
	{"数据库", "db database schema 数据库 数据表"},
	{"容器环境", "container containers 容器"},
	{"可观测性", "tracing telemetry observability 监控 可观测"},
	{"服务接口", "api endpoints endpoint 接口"},
	{"前端页面", "web frontend ui 页面 前端"},
	{"服务端", "backend server 服务端 后端"},
	{"移动端", "mobile 移动端"},
	{"命令行工具", "cli terminal 命令行"},
	{"文件存储", "storage filesystem 文件存储 文件系统"},
	{"文档", "doc docs documentation readme 文档 使用指南"},
	{"示例程序", "example examples demo 示例程序"},
	{"扩展插件", "plugin plugins extension 插件"},
}

var features = []rule{
	{"主题切换", "theme themes 主题切换"},
	{"无障碍适配", "accessibility a11y 无障碍"},
	{"布局", "layout 布局"},
	{"表单", "form forms 表单"},
	{"导航", "navigation navbar sidebar 导航 侧边栏"},
	{"多语言支持", "i18n l10n localization translation 多语言 国际化"},
	{"路由", "route router routing 路由"},
	{"连接池", "pool pooling 连接池"},
	{"缓存", "cache caching 缓存"},
	{"错误处理", "errors error exception 错误处理 异常处理"},
	{"重试", "retry retries 重试"},
	{"并发控制", "concurrency concurrent 并发"},
	{"超时处理", "timeout 超时"},
	{"配置", "config configuration 配置"},
	{"日志", "log logs logging 日志"},
	{"参数校验", "validation validate 参数校验"},
	{"分页", "pagination paging 分页"},
	{"排序", "sort 排序"},
	{"详情页", "detail details 详情"},
	{"列表页", "list 列表"},
	{"预览", "preview 预览"},
	{"检索", "query lookup search 搜索 查询"},
	{"筛选", "filter filtering 筛选"},
	{"同步", "sync 同步"},
	{"自动化", "automation 自动化"},
	{"上传", "upload 上传"},
	{"下载", "download 下载"},
	{"导出", "export 导出"},
	{"导入", "import 导入"},
}

var activities = []rule{
	{"问题修复", "fix bugfix hotfix repair 修复 修正 排障"},
	{"问题排查", "investigate investigation 排查"},
	{"版本升级", "upgrade 升级"},
	{"界面优化", "polish 界面优化"},
	{"回归测试", "regression 回归"},
	{"单元测试", "单元测试"},
	{"集成测试", "集成测试"},
	{"基准测试", "benchmark benchmarks 基准测试"},
	{"测试验收", "test tests testing e2e 测试 验收"},
	{"代码重构", "refactor refactoring 重构"},
	{"界面改版", "redesign ux 改版 重设计"},
	{"性能优化", "performance perf 性能"},
	{"版本发布", "release 发布 发版"},
	{"构建部署", "build deploy deployment 构建 部署"},
	{"迁移", "migrate migration 迁移"},
	{"变更评审", "review 评审 审查 复核"},
	{"功能调整", "feat feature 功能 优化 调整"},
	{"维护", "chore maintain 维护"},
}

func summary(value string) string {
	return describe(value, false)
}

func describe(value string, technical bool) string {
	value = strings.TrimSpace(value)
	if value == "" || utf8.RuneCountInString(value) > 80 || unsafe.MatchString(value) {
		return ""
	}
	words := " " + delimiters.ReplaceAllString(strings.ToLower(value), " ") + " "
	match := func(rules []rule) string {
		for _, r := range rules {
			for _, term := range strings.Fields(r.terms) {
				if term[0] < '\x80' {
					term = " " + term + " "
				}
				if strings.Contains(words, term) {
					return r.label
				}
			}
		}
		return ""
	}
	domain, feature, activity := match(domains), match(features), match(activities)
	if technical {
		if label := qualified(words, value, activity); label != "" {
			return label
		}
	}
	if domain == "" && feature == "" {
		if activity == "功能调整" || activity == "维护" {
			return ""
		}
		return activity
	}
	if feature != "" && !strings.Contains(domain, feature) {
		domain += feature
	}
	if activity != "" && activity != "功能调整" {
		domain += " · " + activity
	}
	return domain
}
