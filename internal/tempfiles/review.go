package tempfiles

import (
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Automatic eligibility and manual review are intentionally separate.
// Evidence is a set of fixed categories, never arbitrary text from a name.
type signals uint32

const (
	incomplete signals = 1 << iota
	repository
	secrets
	persistent
	reservedItem
	hidden
	containsLinks
	containsHardLinks
	pictures
	webFiles
	sourceFiles
	dependencies
	compiled
	testingFiles
	runLogs
	downloads
	forbidden = incomplete | repository | secrets | persistent | reservedItem | hidden
)

var (
	credentialName = regexp.MustCompile(`password|passwd|credentials?|secret|token|cookie|session|private|api[-_ ]?key|access[-_ ]?key|keystore|keychain|keyring|vault|certificate|sensitive|wallet|oauth|signing|login[-_ ]?data|user[-_ ]?data|密钥|凭据|会话|密码|证书|账号|隐私|(^|[._ -])(auth|env|venv|keys?|ssh|id_rsa|id_ed25519|pem|pfx|p12|crt|cert|cer|jks|kdbx|gpg|pgp|netrc|npmrc|pypirc|profile|profiles|secrets?|kubeconfig)([._ -]|$)`)
	persistentName = regexp.MustCompile(`backup|back[-_ ]?up|database|sqlite|postgres|mysql|leveldb|indexeddb|history|transcript|conversation|数据库|备份|(^|[._ -])(bak|dump|db|db3|mdb|sql|rdb|rocksdb|snapshot|backups?|wal|shm|config|settings|cfg|conf|plist|ini|credential)([._ -]|$)|~$`)
)

func dotTemp(name string) bool {
	if len(name) != 10 || !strings.HasPrefix(name, ".tmp") {
		return false
	}
	var upper, lower, digit bool
	for _, c := range name[4:] {
		switch {
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= '0' && c <= '9':
			digit = true
		default:
			return false
		}
	}
	return upper && lower && digit
}

func nameGuards(name string) signals {
	switch {
	case name == ".git" || name == ".gitmodules" || name == ".hg" || name == ".svn" || name == ".bzr" || strings.HasSuffix(name, ".git"):
		return repository
	case !utf8.ValidString(name) || strings.ContainsAny(name, "\\:") || strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }):
		return incomplete
	case credentialName.MatchString(name):
		return secrets
	case persistentName.MatchString(name):
		return persistent
	case strings.HasPrefix(name, "."):
		return hidden
	case reserved(name) && name != "yarn.lock" && name != "bun.lock" && name != "cargo.lock" && name != "poetry.lock":
		return reservedItem
	}
	return 0
}

func describeChild(name string, m metadata, parent string) signals {
	// Familiar dependency layout markers are not personal hidden folders.
	// Their children still undergo every check, including .git and .env.
	if strings.EqualFold(parent, "node_modules") && ((m.dir && name == ".bin") || (m.regular && name == ".package-lock.json")) {
		return dependencies
	}
	if guard := nameGuards(name); guard != 0 {
		return guard
	}
	if m.dir {
		switch name {
		case "node_modules", "vendor", "pods", "site-packages":
			return dependencies
		case "dist", "build", "target", "artifacts":
			return compiled
		case "test", "tests", "reports", "coverage", "e2e", "test-results", "screenshots":
			return testingFiles
		case "src", "scripts":
			return sourceFiles
		}
		return 0
	}
	if !m.regular {
		return 0
	}
	switch name {
	case "package.json", "package-lock.json", "yarn.lock", "pnpm-lock.yaml", "go.mod", "go.sum", "cargo.lock", "poetry.lock", "bun.lock", "requirements.txt":
		return dependencies
	}
	switch filepath.Ext(name) {
	case ".png", ".jpeg", ".jpg", ".webp", ".gif", ".avif", ".bmp", ".tiff":
		return pictures
	case ".html", ".htm", ".css", ".scss", ".vue", ".jsx", ".tsx":
		return webFiles
	case ".go", ".c", ".cc", ".cpp", ".h", ".py", ".rb", ".sh", ".bash", ".zsh", ".js", ".mjs", ".cjs", ".ts", ".rs", ".java", ".kt", ".lua", ".swift", ".php":
		return sourceFiles
	case ".log", ".jsonl", ".ndjson", ".trace":
		return runLogs
	}
	switch fileKind(name) {
	case build, cache:
		return compiled
	case test:
		return testingFiles
	case download:
		return downloads
	}
	return 0
}

func (e *Entry) explain(s signals) {
	switch {
	case s&repository != 0:
		e.Purpose, e.Caution = "含 Git 或其他版本仓库", "可能包含未提交的项目内容，不能整体移除。"
	case s&secrets != 0:
		e.Purpose, e.Caution = "可能含凭据或私有环境", "名称提示可能含凭据、密钥或私有环境，已阻止移除。"
	case s&persistent != 0:
		e.Purpose, e.Caution = "可能含持久化数据", "发现配置、数据库或备份相关项，不能整体移除。"
	case s&reservedItem != 0 || e.Kind == system:
		e.Purpose, e.Caution = "系统或程序保留项", "名称符合系统或程序保留项规则，不能移除。"
	case s&incomplete != 0:
		e.Purpose, e.Caution = "未完整核验的临时项", "有不可读取、受限或无法核验的内容，不能移除。"
	case s&hidden != 0:
		e.Purpose, e.Caution = "隐藏数据", "含未核实的隐藏项，不能移除。"
	}
	if e.Caution != "" {
		return
	}
	switch {
	case e.Empty:
		e.Purpose = "空临时目录"
	case s&pictures != 0 && s&(webFiles|runLogs|testingFiles|sourceFiles) != 0:
		e.Purpose = "界面验收与运行记录"
	case s&webFiles != 0 && s&(sourceFiles|dependencies) != 0:
		e.Purpose = "网页开发与调试工作区"
	case s&webFiles != 0:
		e.Purpose = "网页与静态资源"
	case s&pictures != 0:
		e.Purpose = "图片与截图资料"
	case s&(testingFiles|compiled) != 0:
		e.Purpose = "构建或测试工作区"
	case s&dependencies != 0:
		e.Purpose = "软件依赖与开发环境"
	case s&sourceFiles != 0:
		e.Purpose = "程序源码与调试脚本"
	case s&runLogs != 0 || e.Kind == logs:
		e.Purpose = "程序日志与中间结果"
	case s&downloads != 0 || e.Kind == download:
		e.Purpose = "软件包下载文件"
	case e.Kind == build:
		e.Purpose = "程序编译中间文件"
	case e.Kind == test:
		e.Purpose = "测试运行产物"
	case e.Kind == cache:
		e.Purpose = "应用运行缓存"
	default:
		e.Purpose = "用途待确认的临时项"
	}
	if e.Eligible || !e.Dir {
		e.Caution = e.Reason
		return
	}
	e.Manual = true
	var evidence []string
	for _, part := range []struct {
		flag  signals
		label string
	}{
		{pictures, "图片"}, {webFiles, "网页"}, {sourceFiles, "源码或脚本"}, {dependencies, "依赖包"},
		{compiled, "构建文件"}, {testingFiles, "测试产物"}, {runLogs, "日志"}, {downloads, "下载包"},
	} {
		if s&part.flag != 0 {
			evidence = append(evidence, part.label)
		}
	}
	switch {
	case e.Empty:
		e.Caution = "目录当前为空，仍可能由程序使用，仅可单独核对。"
	case len(evidence) > 0:
		e.Caution = "目录含" + strings.Join(evidence, "、") + "，可能有唯一副本，仅可单独核对。"
	default:
		e.Caution = "内容用途无法完整判断，请先确认不再需要，仅可单独核对。"
	}
	if s&containsLinks != 0 {
		e.Caution += "仅移动链接本身。"
	}
	if s&containsHardLinks != 0 {
		e.Caution += "硬链接未计入可释放量。"
	}
}
