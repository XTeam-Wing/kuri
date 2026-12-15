package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"kuri/internal/advice"
	"kuri/internal/scan"
)

type receipt struct {
	Permanent   bool   `json:"permanent,omitempty"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Destination string `json:"destination"`
	Private     int64  `json:"private"`
	Size        int64  `json:"size"`
	When        int64  `json:"when"`
	Inode       uint64 `json:"inode"`
	Restored    int64  `json:"restored"`
	Worktree    bool   `json:"worktree,omitempty"`
	Artifact    bool   `json:"artifact,omitempty"`
	Temporary   bool   `json:"temporary,omitempty"`
}
type outcome struct {
	Moved  int      `json:"moved"`
	Failed []string `json:"failed"`
}

func (instance *app) take(input request) ([]advice.Item, error) {
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.busy || instance.last.Scanning {
		return nil, errors.New("请等待当前任务结束")
	}
	if input.Confirm != "trash" || len(input.IDs) == 0 || len(input.IDs) > 256 {
		return nil, errors.New("请确认选中的清理项")
	}
	var selection []advice.Item
	for _, id := range input.IDs {
		item, ok := instance.items[id]
		if !ok || item.Action != "trash" || !eligible(item) {
			return nil, errors.New("列表已变化，请重新核对")
		}
		for _, other := range selection {
			if item.Path == other.Path || strings.HasPrefix(item.Path, other.Path+"/") || strings.HasPrefix(other.Path, item.Path+"/") {
				return nil, errors.New("所选目录存在重复或包含关系")
			}
		}
		selection = append(selection, item)
	}
	instance.busy = true
	instance.pending = nil
	instance.artifactPlan = nil
	return selection, nil
}

func (instance *app) release() {
	instance.clearMaps()
	instance.watch.Reset()
	instance.mu.Lock()
	defer instance.mu.Unlock()
	instance.busy = false
	instance.manual = nil
	instance.artifactRun = artifactProgress{}
	instance.forcePlan = nil
	instance.resetOrganizer()
}

func (instance *app) trash(ctx context.Context, input request) (outcome, error) {
	result := outcome{Failed: []string{}}
	selected, err := instance.take(input)
	if err != nil {
		return result, err
	}
	defer instance.release()
	for _, item := range selected {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		rec, err := instance.moveOne(ctx, item)
		if err != nil {
			result.Failed = append(result.Failed, fmt.Sprintf("%s · %v", item.Name, err))
			continue
		}
		result.Moved++
		instance.mu.Lock()
		instance.history = append([]receipt{rec}, instance.history...)
		delete(instance.items, item.ID)
		err = instance.persist("history.json", instance.history)
		instance.saveScan()
		instance.mu.Unlock()
		if err != nil {
			result.Failed = append(result.Failed, "未能保存恢复记录，请在访达的废纸篓中查看。已停止处理。")
			break
		}
	}
	return result, nil
}

func (instance *app) moveOne(ctx context.Context, item advice.Item) (receipt, error) {
	var rec receipt
	if err := advice.Check(ctx, instance.home, item); err != nil {
		return rec, err
	}
	original, err := os.Lstat(item.Path)
	if err != nil || !original.IsDir() || !item.SameDirectory(original) {
		return rec, errors.New("目录已失效")
	}
	detail, err := scan.Tree(ctx, item.Path, 0)
	if err != nil || detail.Errors != 0 || detail.Size != item.Size || detail.Private != item.Private || detail.Unknown != item.Unknown || detail.Files != item.Files || detail.Modified != item.Modified {
		return rec, errors.New("内容已变化或无法完整读取，已跳过，请重新扫描")
	}
	if err = instance.recheck(ctx, item); err != nil {
		return rec, err
	}
	if err = advice.Check(ctx, instance.home, item); err != nil {
		return rec, err
	}
	current, err := os.Lstat(item.Path)
	if err != nil || !os.SameFile(original, current) || !item.SameDirectory(current) || !current.IsDir() || ctx.Err() != nil {
		return rec, errors.New("目录发生变化，已跳过")
	}
	dest, err := instance.move(item.Path)
	if err != nil {
		return rec, err
	}
	return receipt{ID: randomID(), Name: item.Name, Path: item.Path, Destination: dest, Size: detail.Size, Private: detail.Private,
		When: time.Now().Unix(), Inode: original.Sys().(*syscall.Stat_t).Ino}, nil
}

func (instance *app) restore(id string) error {
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.busy || instance.last.Scanning {
		return errors.New("请等待本次扫描或清理完成")
	}
	for index := range instance.history {
		rec := &instance.history[index]
		if rec.ID != id || rec.Restored != 0 || rec.Permanent {
			continue
		}
		rel, err := filepath.Rel(instance.home, rec.Path)
		parent, resolveErr := filepath.EvalSymlinks(filepath.Dir(rec.Path))
		allowed := err == nil && rel != "." && filepath.IsLocal(rel)
		if rec.Temporary {
			allowed = !rec.Worktree && trustedParent(instance.tempRoots(), filepath.Dir(rec.Path))
		}
		if !allowed || filepath.Clean(rec.Path) != rec.Path || resolveErr != nil || parent != filepath.Dir(rec.Path) || filepath.Dir(rec.Destination) != filepath.Join(instance.home, ".Trash") {
			return errors.New("原位置不可用，请在访达中检查废纸篓")
		}
		trashRoot, err := filepath.EvalSymlinks(filepath.Dir(rec.Destination))
		if err != nil || trashRoot != filepath.Join(instance.home, ".Trash") || filepath.Clean(rec.Destination) != rec.Destination {
			return errors.New("废纸篓位置已变化")
		}
		current, err := os.Lstat(rec.Destination)
		if err != nil || (rec.Artifact && (!current.Mode().IsRegular() || rec.Worktree)) ||
			(!rec.Artifact && !current.IsDir()) || current.Sys().(*syscall.Stat_t).Ino != rec.Inode {
			return errors.New("废纸篓中的项目已变动或不可访问，请在访达中检查")
		}
		if _, err = os.Lstat(rec.Path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("原路径已有内容，未覆盖。请在访达中手动恢复")
		}
		if rec.Worktree {
			err = advice.RestoreTree(instance.base, instance.home, rec.Destination, rec.Path)
		} else {
			err = renameExclusive(rec.Destination, rec.Path)
		}
		if err != nil {
			return errors.New("无法安全恢复，请在访达中检查原位置与废纸篓")
		}
		rec.Restored = time.Now().Unix()
		instance.manual = nil
		instance.forcePlan = nil
		instance.resetOrganizer()
		instance.pending = nil
		instance.artifactPlan = nil
		instance.watch.Reset()
		instance.last.Finished = 0
		instance.saveScan()
		instance.clearMaps()
		return instance.persist("history.json", instance.history)
	}
	return errors.New("没有待恢复的记录")
}
