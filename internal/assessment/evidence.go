package assessment

import (
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"kuri/internal/advice"
	"kuri/internal/engine"
)

// Candidate contains local facts used for classification. Only the closed
// vocabulary returned by NewEvidence is eligible for automatic assessment.
type Candidate struct {
	Kind, Tag, Name, Batch  string
	Modified, Size, Private int64
	Eligible, Log           bool
}

// All fields are categories. No free-text source, user-visible reason, Git
// reference, exact size, timestamp or path is serialized or used as a key.
type Evidence struct {
	Batch       string `json:"同目录同类候选,omitempty"`
	Attribution string `json:"归属依据,omitempty"`
	Reference   string `json:"容器引用,omitempty"`
	Created     string `json:"距卷创建,omitempty"`
	Signal
	Origin   string `json:"来源类别,omitempty"`
	Age      string `json:"距最近修改,omitempty"`
	FileType string `json:"文件类型,omitempty"`
	Files    string `json:"文件数区间,omitempty"`
	Git      string `json:"版本状态,omitempty"`
	Scope    string `json:"审核范围,omitempty"`
	Recovery string `json:"重建成本,omitempty"`
	Share    string `json:"空间分布,omitempty"`
}

func evidenceOrigin(item advice.Item) string {
	switch item.Group {
	case "worktree":
		if task := Purpose(item); worktreeLabel.MatchString(task) {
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

func evidenceType(row Candidate, item advice.Item) string {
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
		if !row.Log {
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

func NewEvidence(row Candidate, item advice.Item, s Signal, now time.Time) Evidence {
	e := Evidence{Batch: row.Batch, Signal: s, Origin: evidenceOrigin(item), FileType: evidenceType(row, item), Recovery: recoveryFor(s.Purpose)}
	e.Age = ageBucket(row.Modified, now)
	if item.Group == "docker" && engine.VolumePurpose(item) != "" {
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
	case row.Eligible:
		e.Scope = inScope
	default:
		e.Scope = scopeBands[2]
	}
	return e
}
