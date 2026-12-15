package main

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"kuri/internal/desktop"
)

// Report only the status of Kuri's own receipts. Other entries are counted at
// the root; their names and contents never enter the response or scan cache.
type recoveryReport struct {
	Entries []recoveryEntry `json:"entries"`
	Present int             `json:"present"`
	Private int64           `json:"private"`
	Other   *int            `json:"other"`
	Warning string          `json:"warning,omitempty"`
}

type recoveryEntry struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Status   string `json:"status"`
}

func recoveryCategory(r receipt) string {
	switch {
	case r.Temporary:
		return "临时文件"
	case r.Worktree:
		return "工作树"
	case r.Artifact:
		return "工作树产物"
	case filepath.Base(r.Path) == "node_modules", strings.HasSuffix(r.Path, "/go/pkg/mod"),
		strings.HasSuffix(r.Path, "/pnpm/store"), strings.Contains(r.Name, "运行时"):
		return "开发依赖"
	case strings.Contains(r.Name, "更新"), strings.Contains(r.Name, "安装包"), strings.Contains(r.Name, "待安装"):
		return "安装与更新"
	case strings.Contains(r.Name, "模型"):
		return "模型"
	case strings.Contains(r.Name, "日志"):
		return "日志"
	case strings.Contains(r.Name, "缓存"), strings.Contains(r.Name, "索引"):
		return "缓存与索引"
	default:
		return "其他记录"
	}
}

type recoveryRoot struct {
	dir *os.Root
	dev int32
}

var errRecovery = errors.New("未能核对废纸篓中的项目，请刷新清理记录或在访达中检查")

func openRecoveryRoot(home string) (*recoveryRoot, error) {
	if !filepath.IsAbs(home) || home == "/" || filepath.Clean(home) != home {
		return nil, errRecovery
	}
	path := filepath.Join(home, ".Trash")
	if resolved, err := filepath.EvalSymlinks(path); err != nil || resolved != path {
		return nil, errRecovery
	}
	parent, err := os.Lstat(home)
	if err != nil || !parent.IsDir() {
		return nil, errRecovery
	}
	before, err := os.Lstat(path)
	if err != nil || !before.IsDir() {
		return nil, errRecovery
	}
	st := before.Sys().(*syscall.Stat_t)
	if st.Uid != uint32(os.Getuid()) || st.Dev != parent.Sys().(*syscall.Stat_t).Dev {
		return nil, errRecovery
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return nil, errRecovery
	}
	if info, err := dir.Stat("."); err != nil || !os.SameFile(info, before) {
		dir.Close()
		return nil, errRecovery
	}
	return &recoveryRoot{dir, st.Dev}, nil
}

func (root *recoveryRoot) status(r receipt) string {
	if r.Permanent {
		return "permanent"
	}
	if r.Restored != 0 {
		return "restored"
	}
	if root == nil || r.ID == "" || r.Inode == 0 || r.Worktree && r.Artifact ||
		filepath.Clean(r.Destination) != r.Destination || filepath.Dir(r.Destination) != root.dir.Name() ||
		r.Private < 0 || r.Size < r.Private {
		return "unknown"
	}
	info, err := root.dir.Lstat(filepath.Base(r.Destination))
	if os.IsNotExist(err) {
		return "missing"
	}
	if err != nil {
		return "unknown"
	}
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Dev != root.dev || stat.Ino != r.Inode || stat.Uid != uint32(os.Getuid()) ||
		(r.Artifact && !info.Mode().IsRegular()) || (!r.Artifact && !info.IsDir()) {
		return "changed"
	}
	return "present"
}

// Use the historical exclusive byte count only for matching destinations.
// Neither a directory mtime nor an inode identifies how much APFS will free.
func (a *app) recovery() recoveryReport {
	a.mu.Lock()
	records := slices.Clone(a.history)
	a.mu.Unlock()

	report := recoveryReport{Entries: make([]recoveryEntry, 0, len(records))}
	root, err := openRecoveryRoot(a.home)
	if err == nil {
		defer root.dir.Close()
		file, err := root.dir.Open(".")
		if err == nil {
			names, err := file.Readdirnames(-1)
			file.Close()
			if err == nil {
				total := len(names)
				report.Other = &total
			}
		}
	}
	if report.Other == nil {
		report.Warning = "无法完整读取当前用户的废纸篓，请检查访问权限或在访达中核对。"
	}
	seen := make(map[uint64]bool)
	for _, r := range records {
		status := root.status(r)
		if status == "present" {
			if seen[r.Inode] || r.Private > math.MaxInt64-report.Private {
				status = "unknown"
			} else {
				seen[r.Inode] = true
				report.Present++
				report.Private += r.Private
			}
		}
		report.Entries = append(report.Entries, recoveryEntry{r.ID, recoveryCategory(r), status})
	}
	if report.Other != nil {
		if *report.Other < report.Present {
			report.Other = nil
			report.Warning = "核对期间废纸篓发生变化，请刷新记录。"
		} else {
			*report.Other -= report.Present
		}
	}
	return report
}

// The client identifies one receipt, never the target path. Revalidate after
// the list is shown, before asking Finder to select the item.
func (a *app) recoveryPath(input request) (string, error) {
	if input.Confirm != "recovery" || input.ID == "" || input.Path != "" || len(input.IDs) != 0 {
		return "", errRecovery
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.history {
		if r.ID != input.ID {
			continue
		}
		root, err := openRecoveryRoot(a.home)
		if err != nil {
			return "", errRecovery
		}
		defer root.dir.Close()
		if root.status(r) != "present" {
			return "", errRecovery
		}
		return r.Destination, nil
	}
	return "", errRecovery
}

func (a *app) revealRecovery(input request) error {
	path, err := a.recoveryPath(input)
	if err != nil {
		return err
	}
	return desktop.Reveal(path)
}
