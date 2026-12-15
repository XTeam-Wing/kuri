package contextinfo

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Only constrained numeric versions following an explicit product/release
// marker are displayable. Never echo arbitrary slug fragments, dates or IDs.
var (
	version     = regexp.MustCompile(`(?i)(?:^|[/_.-])(?:release[/_.-]+v?|v)([0-9]{1,3})[._-]([0-9]{1,3})[._-]([0-9]{1,3})(?:$|[/_.-])`)
	stageNumber = regexp.MustCompile(`(?:^| )(?:stage|phase|阶段) ?([1-9][0-9]?)(?: |$)`)
)

type tokens string

func (t tokens) has(aliases string) bool {
	for _, a := range strings.Fields(aliases) {
		if strings.Contains(string(t), " "+a+" ") {
			return true
		}
	}
	return false
}

func (t tokens) role() string {
	switch {
	case t.has("worker workers"):
		return "执行节点"
	case t.has("web frontend ui"):
		return "前端"
	case t.has("server backend"):
		return "服务端"
	case t.has("cli"):
		return "命令行"
	}
	return ""
}

// Keep structured branch hints independent of repository names. Only pair a
// stage number with a known role; numbers alone are not evidence of a task.
func qualified(words, raw, activity string) string {
	t := tokens(words)
	role := t.role()
	if v := version.FindStringSubmatch(raw); v != nil && (t.has("release") || role != "") {
		return role + "发布 v" + strings.Join(v[1:], ".")
	}
	if n := stageNumber.FindStringSubmatch(words); n != nil && role != "" {
		return role + "第 " + n[1] + " 阶段"
	}
	var label string
	switch {
	case t.has("test tests testing specs spec e2e benchmark benchmarks"):
		switch {
		case t.has("unit"):
			label = "单元测试"
		case t.has("integration"):
			label = "集成测试"
		case t.has("e2e"):
			label = "端到端测试"
		case t.has("smoke"):
			label = "冒烟测试"
		case t.has("snapshot"):
			label = "快照测试"
		case t.has("performance perf benchmark benchmarks"):
			label = "基准测试"
		default:
			return ""
		}
		switch {
		case t.has("component components"):
			label = "组件" + label
		case t.has("api endpoint"):
			label = "接口" + label
		default:
			label = role + label
		}
	case t.has("ci pipeline"):
		switch {
		case t.has("lint format formatting"):
			label = "流水线代码规范检查"
		case t.has("package packaging"):
			label = "流水线打包"
		case t.has("publish release"):
			label = "流水线发布"
		default:
			return ""
		}
	case t.has("image") && t.has("build builder container"):
		label = "容器镜像构建"
	case t.has("form forms") && t.has("validate validation"):
		label = role + "表单校验"
	case role == "前端" && t.has("responsive"):
		label = "前端响应式布局"
	case role == "前端" && t.has("chunk bundle"):
		label = "前端资源打包"
	case role != "" && t.has("release"):
		label = role + "发布"
	default:
		return ""
	}
	switch activity {
	case "问题修复", "版本升级", "问题排查", "回归测试", "代码重构":
		label += " · " + activity
	}
	return label
}

// Only the grouping directory between a recognized worktree root and the
// checkout is a task slug. A repository's own basename is never a task clue.
func taskSlug(home, root string) string {
	for _, base := range []string{".codex/worktrees", ".codex-workspaces/worktrees", ".gemini/antigravity/worktrees", ".antigravity/worktrees"} {
		if filepath.Dir(filepath.Dir(root)) == filepath.Join(home, base) {
			slug := filepath.Base(filepath.Dir(root))
			if len(slug) > 4 && strings.ContainsAny(slug, "-_") {
				return slug
			}
		}
	}
	return ""
}

// Detached worktrees sharing a commit may serve unrelated tasks. Infer a
// purpose only when two independent directories agree on a single activity.
// No repository, product, output file name or raw directory name is retained.
func artifactPurpose(root string) string {
	common := map[string]bool{}
	for _, parent := range []string{".local", "outputs"} {
		dir := filepath.Join(root, parent)
		if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
			return ""
		}
		f, err := os.Open(dir)
		if err != nil {
			return ""
		}
		entries, err := f.ReadDir(257)
		f.Close()
		if err != nil || len(entries) > 256 {
			return ""
		}
		found := map[string]bool{}
		for _, e := range entries {
			if !e.IsDir() || len(e.Name()) > 80 || unsafe.MatchString(e.Name()) {
				continue
			}
			t := tokens(" " + delimiters.ReplaceAllString(strings.ToLower(e.Name()), " ") + " ")
			for _, r := range []rule{
				{"前端构建", "web frontend"},
				{"服务端构建", "server backend"},
				{"集成测试", "integration"},
				{"端到端测试", "e2e"},
				{"基准测试", "benchmark benchmarks"},
				{"单元测试", "unit"},
				{"版本发布", "release"},
			} {
				if !t.has(r.terms) {
					continue
				}
				switch r.label {
				case "前端构建", "服务端构建":
					if !t.has("build builds bundle dist artifacts") {
						continue
					}
				case "版本发布":
					if !t.has("build builds artifacts package packages dist") {
						continue
					}
				default:
					if !t.has("test tests results report reports coverage") {
						continue
					}
				}
				found[r.label] = true
			}
		}
		if parent == ".local" {
			common = found
		} else {
			for label := range common {
				if !found[label] {
					delete(common, label)
				}
			}
		}
	}
	if len(common) == 1 {
		for label := range common {
			return label
		}
	}
	return ""
}

func weak(label string) bool {
	return utf8.RuneCountInString(label) <= 2 || label == "开发环境" || label == "功能调整"
}
