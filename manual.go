package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"kuri/internal/advice"
	"kuri/internal/localmodel"
	"kuri/internal/scan"
)

// Never serialize a permit's identity checks or restore it across launches.
type manualPermit struct {
	Ticket     string         `json:"ticket"`
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	Path       string         `json:"path"`
	Basename   string         `json:"basename"`
	Size       int64          `json:"size"`
	Private    int64          `json:"private"`
	Modified   int64          `json:"modified"`
	Files      int64          `json:"files"`
	Impact     string         `json:"impact"`
	Warning    string         `json:"warning"`
	Models     []manualPermit `json:"models,omitempty"`
	UsedByKuri bool           `json:"usedByKuri,omitempty"`
	inode      uint64
	item       advice.Item
	stamp      [32]byte
	revision   int
	expires    time.Time
}

var staleManual = errors.New("目录或确认信息已变化，请重新核对后再移除")

var modelFolder = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*--[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Offer only independently identified ModelScope snapshots. Every alternative
// keeps the parent fingerprint and process checks. The request can select a
// server-issued ticket, but cannot specify an arbitrary child to traverse.
func modelOptions(ctx context.Context, home string, parent manualPermit) ([]manualPermit, error) {
	if parent.Path != filepath.Join(home, ".cache/modelscope/models") {
		return nil, nil
	}
	dir, err := scan.Tree(ctx, parent.Path, 1)
	if err != nil || dir.Errors != 0 || dir.Inode != parent.inode || dir.Device != parent.item.Device {
		return nil, staleManual
	}
	var options []manualPermit
	for _, child := range dir.Children {
		if !child.Dir || child.Device != dir.Device || child.Inode == 0 || child.Size <= 0 ||
			child.Unknown != 0 || child.Files <= 0 || !modelFolder.MatchString(child.Name) ||
			filepath.Join(parent.Path, child.Name) != child.Path {
			continue
		}
		info, err := os.Lstat(child.Path)
		if err != nil || !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
			continue
		}
		snap, err := os.Lstat(filepath.Join(child.Path, "snapshots"))
		if err != nil || !snap.IsDir() {
			continue
		}
		p := parent
		p.Ticket, p.Path, p.Basename, p.inode = randomID(), child.Path, child.Name, child.Inode
		p.Name = "ModelScope · " + child.Name
		p.Size, p.Private, p.Modified, p.Files = child.Size, child.Private, child.Modified, child.Files
		p.Impact = "移走此模型的所有本地版本，其他模型目录保留。"
		p.UsedByKuri = strings.EqualFold(child.Name, localmodel.ModelDirectory)
		p.Warning = "其他程序可能依赖此模型，请先确认需要时能重新下载。"
		if p.UsedByKuri {
			p.Warning = "栗子的离线分析依赖这个模型。移走后需恢复权重才能继续使用本机 Qwen。"
		}
		options = append(options, p)
	}
	return options, ctx.Err()
}

func (p *manualPermit) sameTarget(info os.FileInfo) bool {
	if info == nil || !info.IsDir() || p.inode == 0 {
		return false
	}
	stat := info.Sys().(*syscall.Stat_t)
	return stat.Dev == p.item.Device && stat.Ino == p.inode && stat.Uid == uint32(os.Getuid())
}

func manualIdentity(item advice.Item) advice.Item {
	// A background explanation may finish while the user reviews a permit.
	// Display-only text cannot grant or revoke the directory identity.
	item.AI, item.Method, item.Provider = "", "", ""
	return item
}

func (a *app) checkManualActivity(ctx context.Context, item advice.Item) error {
	if a.loadUsage == nil {
		return staleManual
	}
	usage := a.loadUsage(ctx, a.home)
	if err := ctx.Err(); err != nil {
		return err
	}
	if usage == nil || !usage.Complete {
		return errors.New("无法确认目录是否空闲，请稍后重新扫描")
	}
	if msg := usage.Reason(item.Path); msg != "" {
		return errors.New(msg + "请关闭相关应用或终端后重新扫描。")
	}
	return nil
}

func manualWarning(home string, item advice.Item) string {
	switch {
	case item.Path == filepath.Join(home, ".cache/modelscope/models"):
		return "栗子复用本机 Qwen，移走可能使离线 AI 失效。此操作会移动整个模型目录。"
	case item.Path == filepath.Join(home, ".cache/codex-runtimes"):
		return "请先结束依赖此运行时的 Codex 任务。移走后可能需要联网重装运行时。"
	case strings.Contains(item.Name, "模型"):
		return "将移动整个模型目录，离线功能可能失效。请先确认模型能够重新获取。"
	case item.Group == "deps":
		return "项目与自动化任务可能依赖这里的文件。请先确认工具链和依赖可以重新安装。"
	case strings.Contains(item.Name, "日志"):
		return "旧日志无法重新生成，请先确认后续排查不再需要这些记录。"
	case strings.Contains(item.Name, "更新") || strings.Contains(item.Name, "待安装"):
		return "更新程序可能需要这些安装文件，请先确认更新已完成并退出应用。"
	default:
		return "将整体移动此目录及其中的所有文件。请先退出相关应用并确认无需保留本地数据。"
	}
}

func (a *app) previewManual(ctx context.Context, id string) (*manualPermit, error) {
	a.mu.Lock()
	if a.busy || a.last.Scanning {
		a.mu.Unlock()
		return nil, errors.New("请等待当前操作结束")
	}
	a.manual = nil
	item, ok := a.items[id]
	revision := a.generation
	a.mu.Unlock()
	if !ok || id != item.ID || !advice.ManualAllowedAt(a.home, item) {
		return nil, errors.New("此项无法单独移除，请先退出相关应用并重新扫描")
	}
	if err := a.checkManualActivity(ctx, item); err != nil {
		return nil, err
	}
	stamp, err := advice.ManualFingerprint(ctx, a.home, item)
	if err != nil {
		return nil, err
	}
	_, impact := classify(item)
	p := manualPermit{
		Ticket: randomID(), ID: id, Name: item.Name, Path: item.Path, Basename: filepath.Base(item.Path),
		Size: item.Size, Private: item.Private, Modified: item.Modified, Files: item.Files,
		Impact: impact, Warning: manualWarning(a.home, item), item: item, stamp: stamp,
		inode: item.Inode, revision: revision, expires: time.Now().Add(3 * time.Minute),
	}
	p.Models, err = modelOptions(ctx, a.home, p)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil || a.busy || a.last.Scanning || a.generation != revision || manualIdentity(a.items[id]) != manualIdentity(item) {
		return nil, staleManual
	}
	a.pending, a.artifactPlan = nil, nil
	saved := p
	saved.Models = slices.Clone(p.Models)
	a.manual = &saved
	return &p, nil
}

func (a *app) moveManual(ctx context.Context, input request) error {
	a.mu.Lock()
	p := a.manual
	if p != nil && input.Confirm != p.Ticket {
		for i := range p.Models {
			if input.Confirm == p.Models[i].Ticket {
				p = &p.Models[i]
				break
			}
		}
	}
	if p == nil || a.last.Scanning || a.busy || p.revision != a.generation ||
		time.Now().After(p.expires) || input.Confirm != p.Ticket || input.ID != p.ID ||
		input.Path != p.Path || input.Name != p.Basename || len(input.IDs) != 0 ||
		manualIdentity(a.items[p.ID]) != manualIdentity(p.item) || a.move == nil {
		a.mu.Unlock()
		return staleManual
	}
	a.manual, a.pending, a.artifactPlan = nil, nil, nil
	a.busy = true
	a.mu.Unlock()
	defer a.release()

	before, err := os.Lstat(p.Path)
	if err != nil || !p.sameTarget(before) {
		return staleManual
	}
	stamp, err := advice.ManualFingerprint(ctx, a.home, p.item)
	if err != nil {
		return err
	}
	if stamp != p.stamp {
		return staleManual
	}
	// Refresh the process snapshot after the potentially lengthy tree walk.
	if err := a.checkManualActivity(ctx, p.item); err != nil {
		return err
	}
	// A writer can modify a child and close it during the process probe
	// without changing the parent directory's modification time.
	if final, err := advice.ManualFingerprint(ctx, a.home, p.item); err != nil || final != p.stamp {
		return staleManual
	}
	current, err := os.Lstat(p.Path)
	if err != nil || !p.sameTarget(current) || !os.SameFile(current, before) ||
		!current.ModTime().Equal(before.ModTime()) || !advice.ManualAllowedAt(a.home, p.item) ||
		time.Now().After(p.expires) || ctx.Err() != nil {
		return staleManual
	}
	dest, err := a.move(p.Path)
	if err != nil {
		return errors.New("未能移至废纸篓，请检查文件是否正被占用")
	}
	rec := receipt{
		ID: randomID(), Name: p.Name, Path: p.Path, Destination: dest, Inode: p.inode,
		Private: p.Private, Size: p.Size, When: time.Now().Unix(),
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.history = append([]receipt{rec}, a.history...)
	delete(a.items, p.ID)
	a.last.Finished = 0
	err = a.persist("history.json", a.history)
	a.saveScan()
	if err != nil {
		return errors.New("目录已移动，但恢复记录未能保存。请在访达的废纸篓中检查。")
	}
	return nil
}
