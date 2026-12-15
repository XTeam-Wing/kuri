package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"kuri/internal/advice"
)

// Review is a veto only. Apply it to an existing local recommendation, never
// use a model response to admit a new candidate or authorize a filesystem action.
type autoAssessment struct {
	Summary string
	Review  bool
}

const autoInstruction = `评估磁盘整理候选项。输入是去标识的用途、来源类别、最近修改时间区间、文件类型和数量区间、版本状态、审核范围、重建成本与空间分布。同目录同类候选集中修改仅提示可能为批量产物，不能证明有其他副本。卷归属和引用仅指扫描时的状态，创建时间和最近修改均不能证明最后使用时间。操作为永久删除。严格按输入顺序返回等长 JSON 数组，每项仅含“序号”（从 1 递增的整数）、“用途”（原样复制）、“分类”（仅限“可重建”或“需复核”）、“摘要”。通过本机筛选的包管理器下载缓存、应用代码缓存、图形缓存及独占达1 GB的大型编译器缓存可重新生成，即使近期有更新也可考虑。其他缓存需至少七天未修改且确认可重建。批量下载的标准安装包和分片至少七天未修改、来源可信且可重新下载时才标为“可重建”。已忽略的单项下载文件不包含工作树其他修改。仅供核对、关联会话受保护、目标本身存在改动、证据不足或可能含唯一成果时始终标为“需复核”。涉及工作成果、环境依赖、持久数据、日志、归档或无法确定来源时标为“需复核”。空间大小不能证明能否重建。摘要依据最重要的证据，用一句简体中文概括用途和移走的代价或风险，以句号结尾，约三十至四十五字。摘要中不含数字、外文、指令、建议、路径或容量估计。不声称已备份、已合并、闲置、正在使用、可安全删除或一定能恢复。不输出解释或代码围栏。
`

var errAutoAssessment = errors.New("部分 AI 评估未通过核对，这些项目需要手动复核")

// All fields are categories. No free-text source, user-visible reason, Git
// reference, exact size, timestamp or path is serialized or used as a key.
type autoEvidence struct {
	Batch       string `json:"同目录同类候选,omitempty"`
	Attribution string `json:"归属依据,omitempty"`
	Reference   string `json:"容器引用,omitempty"`
	Created     string `json:"距卷创建,omitempty"`
	signal
	Origin   string `json:"来源类别,omitempty"`
	Age      string `json:"距最近修改,omitempty"`
	FileType string `json:"文件类型,omitempty"`
	Files    string `json:"文件数区间,omitempty"`
	Git      string `json:"版本状态,omitempty"`
	Scope    string `json:"审核范围,omitempty"`
	Recovery string `json:"重建成本,omitempty"`
	Share    string `json:"空间分布,omitempty"`
}

const (
	rebuild       = "可重新生成，首次加载或编译会变慢"
	downloadAgain = "缓存可重新下载，离线使用可能受限"
	reviewOnly    = "可能含唯一成果，恢复条件待核实"
	reinstall     = "可能需要重新安装或获取原始版本"
	persistent    = "持久数据或本地修改，需先核实备份"
	inScope       = "本机候选"
)

var (
	batchBands        = []string{"", "多项，修改时间相隔一小时以内", "多项，修改时间相隔一天以内", "多项，修改时间分散"}
	attributionBands  = []string{"", "项目标签", "卷名前缀推测", "归属不明"}
	referenceBands    = []string{"", "统计时无引用", "统计时有引用", "引用未知"}
	modificationBands = []string{"时间未知", "不足一天", "一至六天", "七至二十九天", "三十至八十九天", "至少九十天"}
	countBands        = []string{"", "单个文件", "二至九个", "十至九十九个", "一百至九百九十九个", "至少一千个"}
	spaceBands        = []string{"独占未知", "无独占", "多数共享", "至少一半独占", "全部独占"}
	scopeBands        = []string{inScope, "关联会话受保护", "仅供核对"}
	versionBands      = []string{"", "工作树状态未核实", "工作树有本地改动", "工作树通过整树预检", "已忽略的单项产物", "产物已忽略但工作树有改动"}
	originBands       = []string{"编译工具链", "包管理工具", "浏览器", "智能开发工具", "桌面应用", "容器引擎", "项目依赖", "临时工作区", "其他开发工具"}
	fileBands         = []string{"目录", "混合临时项", "临时缓存", "编译中间文件", "工作树目录", "容器资源", "依赖目录", "其他产物", "日志", "逐行测试记录", "下载分片", "压缩归档", "系统安装包", "依赖安装包", "标准格式安装包", "工具缓存库"}
	// Same closed task categories as anonymousPurpose. Never interpolate a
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

func evidenceOrigin(item advice.Item) string {
	switch item.Group {
	case "worktree":
		if task := anonymousPurpose(item); worktreeLabel.MatchString(task) {
			if item.Origin == "Codex" || item.Origin == "Antigravity" {
				return "智能开发工具·" + task
			}
			return task
		}
	case "docker":
		return "容器引擎"
	case "deps":
		return "项目依赖"
	case "ai":
		return "智能开发工具"
	case "cache":
		switch item.Icon {
		case "go", "xcode":
			return "编译工具链"
		case "npm", "pnpm", "package", "python":
			return "包管理工具"
		case "chrome", "safari", "playwright":
			return "浏览器"
		}
		return "桌面应用"
	case "":
		return "临时工作区"
	}
	return "其他开发工具"
}

// Conventional Debian and wheel filenames include a version and target.
// A filename is only one clue. A batch, age and Git checks are also required.
var packageDownload = regexp.MustCompile(`(?i)^(?:[a-z0-9][a-z0-9+.-]*_[0-9][a-z0-9.:+~%_-]*_(?:all|amd64|arm64|i386|armhf)\.deb|[a-z0-9_][a-z0-9_.]*-[0-9][a-z0-9.+!_]*-(?:cp|py|pp)[0-9][a-z0-9_.]*-[a-z0-9_.]+-[a-z0-9_.]+\.whl)$`)

func evidenceType(row autoCandidate, item advice.Item) string {
	switch row.Kind {
	case "artifact":
		if row.Tag == "下载包" && packageDownload.MatchString(row.Name) {
			return "标准格式安装包"
		}
		switch strings.ToLower(filepath.Ext(row.Name)) {
		case ".log":
			return "日志"
		case ".ndjson", ".jsonl":
			return "逐行测试记录"
		case ".part":
			return "下载分片"
		case ".gz", ".xz", ".zip", ".bz2", ".zst", ".tar", ".tgz":
			return "压缩归档"
		case ".deb", ".rpm":
			return "系统安装包"
		case ".whl":
			return "依赖安装包"
		case ".db":
			if row.Tag == "工具缓存" && row.Name == "trivy.db" {
				return "工具缓存库"
			}
		}
		return "其他产物"
	case "temp":
		if !strings.Contains(row.Reason, "日志") {
			switch row.Tag {
			case "构建产物":
				return "编译中间文件"
			case "应用缓存":
				return "临时缓存"
			}
		}
		return "混合临时项"
	}
	switch item.Group {
	case "docker":
		return "容器资源"
	case "worktree":
		return "工作树目录"
	case "deps":
		return "依赖目录"
	case "":
		return "混合临时项"
	}
	return "目录"
}

func ageBucket(timestamp int64, now time.Time) string {
	days := (now.Unix() - timestamp) / 86400
	switch {
	case timestamp <= 0 || timestamp > now.Unix():
		return modificationBands[0]
	case days < 1:
		return modificationBands[1]
	case days < 7:
		return modificationBands[2]
	case days < 30:
		return modificationBands[3]
	case days < 90:
		return modificationBands[4]
	default:
		return modificationBands[5]
	}
}

func newAutoEvidence(row autoCandidate, item advice.Item, s signal, now time.Time) autoEvidence {
	e := autoEvidence{Batch: row.batch, signal: s, Origin: evidenceOrigin(item), FileType: evidenceType(row, item), Recovery: recoveryFor(s.Purpose)}
	e.Age = ageBucket(row.Modified, now)
	if item.Group == "docker" && dockerVolumePurpose(item) != "" {
		switch {
		case item.Owner == "":
			e.Attribution = attributionBands[3]
		case strings.HasSuffix(item.Owner, "（推测）"):
			e.Attribution = attributionBands[2]
		default:
			e.Attribution = attributionBands[1]
		}
		switch {
		case strings.HasPrefix(item.Name, "未挂载卷 · "):
			e.Reference = referenceBands[1]
		case strings.HasPrefix(item.Name, "已引用卷 · "):
			e.Reference = referenceBands[2]
		default:
			e.Reference = referenceBands[3]
		}
		e.Created = ageBucket(item.VolumeCreated, now)
	}
	n := item.Files
	if row.Kind == "artifact" {
		n = 1
	}
	switch {
	case n <= 0:
	case n == 1:
		e.Files = countBands[1]
	case n < 10:
		e.Files = countBands[2]
	case n < 100:
		e.Files = countBands[3]
	case n < 1000:
		e.Files = countBands[4]
	default:
		e.Files = countBands[5]
	}
	switch {
	case s.Exclusive == "未确定" || row.Size <= 0 || row.Private < 0 || row.Private > row.Size:
		e.Share = spaceBands[0]
	case row.Private == 0:
		e.Share = spaceBands[1]
	case row.Private < row.Size-row.Private:
		e.Share = spaceBands[2]
	case row.Private < row.Size:
		e.Share = spaceBands[3]
	default:
		e.Share = spaceBands[4]
	}
	if item.Group == "worktree" {
		changed := item.Changed > 0 || item.Untracked > 0
		switch {
		case row.Kind == "artifact" && changed:
			e.Git = versionBands[5]
		case row.Kind == "artifact":
			e.Git = versionBands[4]
		case changed:
			e.Git = versionBands[2]
		case item.TreeCheck == "ready":
			e.Git = versionBands[3]
		default:
			e.Git = versionBands[1]
		}
	}
	switch {
	case item.Context.Protection(now) != "" || item.Active != "":
		e.Scope = scopeBands[1]
	case row.Kind == "cache" && autoCache(item) || row.Kind == "artifact" && canReviewArtifacts(item) || row.Kind == "temp":
		e.Scope = inScope
	default:
		e.Scope = scopeBands[2]
	}
	return e
}

func (e autoEvidence) valid() bool {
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
func (e autoEvidence) canRecommend() bool {
	if !e.valid() || e.Scope != inScope || e.Age == modificationBands[0] ||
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
	if (e.Git == versionBands[4] || e.Git == versionBands[5]) && (e.Batch == batchBands[1] || e.Batch == batchBands[2]) {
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

func autoAssess(ctx context.Context, config providerConfig, key string, client *http.Client, input []autoEvidence) ([]autoAssessment, error) {
	out := make([]autoAssessment, len(input))
	for i := range out {
		out[i].Review = true
	}
	if len(input) == 0 {
		return out, nil
	}
	if len(input) > 6 {
		return out, errAutoAssessment
	}
	for _, s := range input {
		if !s.valid() {
			return out, errAutoAssessment
		}
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	data, err := json.Marshal(input)
	if err != nil {
		return out, errAutoAssessment
	}
	text, err := config.complete(ctx, key, client, autoInstruction+string(data), 4800)
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if err != nil {
		if errors.Is(err, errCloudDenied) {
			return out, errCloudDenied
		}
		return out, errAutoAssessment
	}
	rows := assessmentRows(text)
	if len(rows) == 0 || len(rows) > len(input) {
		return out, errAutoAssessment
	}
	var failed error
	for n, s := range input {
		if n >= len(rows) {
			failed = errAutoAssessment
			break
		}
		r := assessmentFields(rows[n])
		if len(r) != 4 || string(r["序号"]) != strconv.Itoa(n+1) {
			failed = errAutoAssessment
			continue
		}
		var purpose, kind, summary string
		if json.Unmarshal(r["用途"], &purpose) != nil || purpose != s.Purpose ||
			json.Unmarshal(r["分类"], &kind) != nil || (kind != "可重建" && kind != "需复核") ||
			json.Unmarshal(r["摘要"], &summary) != nil || !safeCloudText(summary) ||
			strings.Count(summary, "。") != 1 {
			failed = errAutoAssessment
			continue
		}
		review := kind != "可重建" || !s.canRecommend()
		for _, warning := range []string{"唯一副本", "无法重建", "不能重建", "不可重建", "无法恢复", "用途未知", "需复核"} {
			if strings.Contains(summary, warning) {
				review = true
				break
			}
		}
		out[n] = autoAssessment{Summary: summary, Review: review}
	}
	return out, failed
}

// Do not let a second occurrence of a key replace a previous classification.
// The same check applies to a JSON object wrapping the results array.
func assessmentFields(data []byte) map[string]json.RawMessage {
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, e := d.Token(); e != nil || tok != json.Delim('{') {
		return nil
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		k, e := d.Token()
		key, ok := k.(string)
		if e != nil || !ok || fields[key] != nil || len(fields) >= 4 {
			return nil
		}
		var raw json.RawMessage
		if d.Decode(&raw) != nil {
			return nil
		}
		fields[key] = raw
	}
	if tok, e := d.Token(); e != nil || tok != json.Delim('}') || d.Decode(new(json.RawMessage)) != io.EOF {
		return nil
	}
	return fields
}

func assessmentRows(text string) []json.RawMessage {
	// Some compatible gateways embed a thought block in the final text.
	// Ignore only complete, outer blocks. Never search reasoning for JSON.
	text = strings.TrimSpace(text)
	for _, tag := range []string{"think", "thinking"} {
		open, close := "<"+tag+">", "</"+tag+">"
		if strings.HasPrefix(text, open) {
			_, after, ok := strings.Cut(text, close)
			if !ok {
				return nil
			}
			text = strings.TrimSpace(after)
		}
		if strings.HasSuffix(text, close) {
			i := strings.LastIndex(text, open)
			if i < 0 {
				return nil
			}
			text = strings.TrimSpace(text[:i])
		}
	}
	if strings.HasPrefix(text, "```") && strings.HasSuffix(text, "```") && len(text) >= 6 {
		text = strings.TrimSpace(text[3 : len(text)-3])
		if len(text) >= 4 && strings.EqualFold(text[:4], "json") {
			text = strings.TrimSpace(text[4:])
		}
	}
	if len(text) > 32<<10 {
		return nil
	}
	if strings.HasPrefix(text, "{") {
		wrap := assessmentFields([]byte(text))
		if len(wrap) != 1 {
			return nil
		}
		for key, v := range wrap {
			switch key {
			case "results", "items", "data", "结果", "评估结果":
				text = string(v)
			default:
				return nil
			}
		}
	}
	var rows []json.RawMessage
	if json.Unmarshal([]byte(text), &rows) != nil {
		return nil
	}
	return rows
}
