package tempfiles

import (
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	empty     = "空临时目录"
	build     = "构建产物"
	test      = "测试产物"
	download  = "下载缓存"
	logs      = "日志"
	cache     = "应用缓存"
	system    = "系统保留"
	protected = "受保护数据"
	other     = "其他临时项"
)

var (
	pythonDir    = regexp.MustCompile(`^tmp[a-z0-9_]{8}$`)
	randomDir    = regexp.MustCompile(`^(?:tmp|temp)[._-]?([A-Za-z0-9]{6,24})$`)
	generatedDir = regexp.MustCompile(`^(?:go-build|build|xcodebuild|test|pytest|go-test|cargo-install|rustc|pip|npm|yarn|pnpm|node-compile-cache|cache|download)(?:[._-][a-z0-9_-]+|[0-9]{3,})$`)
	secret       = regexp.MustCompile(`password|passwd|credentials?|secret|token|keychain|keystore|private|session|cookie|auth|vault|certificate|config|settings|backup|database|sqlite|history|transcript|conversation|wallet|profile|keyring|密钥|证书|密码|凭据|备份|配置|会话|隐私|数据库|源代码|源码`)
	unsafePart   = regexp.MustCompile(`(^|[. _-])(env|api[-_ ]?key|keys?|ssh|id_rsa|id_ed25519|pem|crt|pfx|p12|cert|db|sql|dump|bak|git|svn|hg|src|source|vendor|node_modules|pods|project|workspace|repo|json|xml|csv|toml|ini|conf|cfg|plist|yaml|yml|swift|ts|tsx|js|jsx|mjs|cjs|cpp|css|html|kt|py|java|rs|h|rb|sh|bash|lua|php|md|docx?|xlsx?|pdf|txt)([. _-]|$)`)
	packageFile  = regexp.MustCompile(`\.(whl|deb|rpm)(\.(part|crdownload))?$`)
)

func privateName(name string) bool {
	return name == "" || name[0] == '.' || !utf8.ValidString(name) || strings.ContainsAny(name, "\\:") ||
		strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) ||
		secret.MatchString(name) || unsafePart.MatchString(name)
}

func reserved(name string) bool {
	for _, p := range []string{"com.apple.", "apple.", "launchd", "ssh-", "gpg-", "systemd-", "powerd", "xpc.", "temporaryitems", "nsird_", "cfnetwork", "coreservices", "securityd"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	switch filepath.Ext(name) {
	case ".lock", ".pid", ".sock", ".socket":
		return true
	}
	return false
}

// A directory prefix is never sufficient for eligibility. Every contained
// regular file must itself have a known artifact type.
func fileKind(name string) string {
	if reserved(name) {
		return system
	}
	if privateName(name) || strings.Contains(name, ".go.") || strings.Contains(name, ".c.") {
		return protected
	}
	switch filepath.Ext(name) {
	case ".o", ".obj", ".a", ".pcm", ".gch", ".swiftmodule", ".swiftdoc", ".class", ".rlib":
		return build
	case ".profraw", ".profdata", ".gcno", ".gcda", ".lcov", ".test":
		return test
	case ".log":
		return logs
	case ".pyc", ".pyo", ".tsbuildinfo":
		return cache
	}
	switch {
	case packageFile.MatchString(name):
		return download
	case name == "coverage.out":
		return test
	case strings.HasSuffix(name, ".go"), strings.HasSuffix(name, ".c"):
		return protected
	}
	return other
}

func randomName(raw string) bool {
	// Python's tempfile uses exactly eight [a-z0-9_] characters after
	// "tmp". Other forms must look random independently of the prefix.
	if pythonDir.MatchString(raw) {
		return true
	}
	m := randomDir.FindStringSubmatch(raw)
	if m == nil {
		return false
	}
	var digit, lower, upper bool
	for _, c := range m[1] {
		digit = digit || c >= '0' && c <= '9'
		lower = lower || c >= 'a' && c <= 'z'
		upper = upper || c >= 'A' && c <= 'Z'
	}
	return lower && upper || digit && (lower || upper)
}

func directoryKind(raw string) string {
	name := strings.ToLower(raw)
	switch {
	case reserved(name):
		return system
	case privateName(name):
		return protected
	case randomName(raw):
		return empty
	case !generatedDir.MatchString(name):
		return other
	case strings.HasPrefix(name, "test"), strings.HasPrefix(name, "pytest"), strings.HasPrefix(name, "go-test"):
		return test
	case strings.HasPrefix(name, "cache"), strings.HasPrefix(name, "node-compile"):
		return cache
	case strings.HasPrefix(name, "pip"), strings.HasPrefix(name, "npm"), strings.HasPrefix(name, "yarn"), strings.HasPrefix(name, "pnpm"), strings.HasPrefix(name, "download"):
		return download
	default:
		return build
	}
}

func (e *Entry) decide(now time.Time, newest int64, children int, content string, unsafe bool) {
	if unsafe && e.Kind != system {
		e.Kind = protected
	}
	if e.Dir && e.Kind == empty && children != 0 {
		if content == "" {
			e.Kind = other
		} else {
			e.Kind = content
		}
	}
	switch e.Kind {
	case system:
		e.Reason = "名称符合系统或程序保留项规则。"
		return
	case protected:
		e.Reason = "含受保护内容或无法完整核验，建议保留。"
		return
	case other:
		e.Reason = "无法确定用途或能否重建，建议保留。"
		return
	}
	if e.Dir && e.Files == 0 && e.Kind != empty {
		e.Reason = "未找到足以确认用途的可重建文件。"
		return
	}
	if e.Unknown != 0 || (e.Private == 0 && e.Kind != empty) {
		e.Reason = "未确认可释放的独占空间。"
		return
	}
	if newest <= 0 || newest > now.Add(-24*time.Hour).UnixNano() {
		e.Reason = "最近一天有变动，建议保留。"
		return
	}
	if (e.Kind == logs || e.hasLogs) && newest > now.Add(-72*time.Hour).UnixNano() {
		e.Reason = "日志或同目录内容近三天有变动。"
		return
	}
	switch e.Kind {
	case empty:
		e.Reason = "临时命名的空目录，请核对任务是否结束。"
	case build:
		e.Reason = "编译中间文件，后续需要重新构建。"
	case test:
		e.Reason = "测试生成文件，请先确认无需保留结果。"
	case download:
		e.Reason = "软件包可能需要重新下载，请确认来源仍可用。"
	case logs:
		e.Reason = "旧日志无法还原，请确认已结束排查。"
	case cache:
		e.Reason = "编译或运行缓存，首次使用时将重新生成。"
	default:
		return
	}
	if e.hasLogs && e.Kind != logs {
		e.Reason += "另含日志，请先核对。"
	}
	e.Eligible = true
}
