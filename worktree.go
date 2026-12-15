package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"kuri/internal/advice"
	"kuri/internal/scan"
)

type treePermit struct {
	advice.TreeReview
	Ticket   string `json:"ticket"`
	item     advice.Item
	expires  time.Time
	original os.FileInfo
}

func (instance *app) previewTree(ctx context.Context, id string) (*treePermit, error) {
	instance.mu.Lock()
	item, ok := instance.items[id]
	generation := instance.generation
	locked := instance.busy || instance.last.Scanning
	instance.mu.Unlock()
	if locked {
		return nil, errors.New("请等待当前任务结束")
	}
	if !ok || item.Group != "worktree" || item.Risk != "review" || !eligible(item) {
		return nil, errors.New("该工作树受保护")
	}
	original, err := os.Lstat(item.Path)
	if err != nil || !original.IsDir() || !item.SameDirectory(original) {
		return nil, errors.New("工作树不在原位置")
	}
	review, err := advice.InspectTree(ctx, instance.home, item)
	if err != nil {
		return nil, err
	}
	if err = instance.recheck(ctx, item); err != nil {
		return nil, err
	}
	permit := &treePermit{TreeReview: review, Ticket: randomID(), item: item, expires: time.Now().Add(3 * time.Minute), original: original}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if generation != instance.generation || instance.busy || instance.last.Scanning {
		return nil, errors.New("扫描已更新，请重新核对")
	}
	instance.pending = permit
	instance.artifactPlan = nil
	return permit, nil
}

func (instance *app) archiveTree(ctx context.Context, input request) error {
	instance.mu.Lock()
	permit := instance.pending
	if instance.busy || instance.last.Scanning || permit == nil || input.Confirm != permit.Ticket ||
		input.ID != permit.item.ID || input.Path != permit.item.Path || time.Now().After(permit.expires) {
		instance.mu.Unlock()
		return errors.New("本次确认已失效，请重新核对工作树")
	}
	instance.pending = nil
	instance.busy = true
	instance.mu.Unlock()
	defer instance.release()
	item := permit.item
	current, err := scan.Tree(ctx, item.Path, 0)
	if err != nil || current.Errors != 0 || current.Modified != item.Modified || current.Size != item.Size || current.Files != item.Files {
		return errors.New("工作树已变化，请重新扫描")
	}
	info, err := os.Lstat(item.Path)
	if err != nil || !item.SameDirectory(info) || !os.SameFile(info, permit.original) {
		return errors.New("工作树位置已变化")
	}
	dst := filepath.Join(instance.home, ".Trash", "Kuri-"+randomID())
	finalCheck := func() error {
		if err := instance.recheck(ctx, item); err != nil {
			return err
		}
		latest, err := os.Lstat(item.Path)
		if err != nil || !item.SameDirectory(latest) || !os.SameFile(latest, permit.original) || time.Now().After(permit.expires) {
			return errors.New("工作树已变化或确认已过期，请重新核对")
		}
		return nil
	}
	if err = advice.MoveTree(ctx, instance.home, item, permit.TreeReview, dst, finalCheck); err != nil {
		return err
	}
	rec := receipt{ID: randomID(), Name: "Git 工作树 · " + item.Name, Path: item.Path, Destination: dst, Private: current.Private, Size: current.Size, When: time.Now().Unix(), Inode: info.Sys().(*syscall.Stat_t).Ino, Worktree: true}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	for id, other := range instance.items {
		if other.Path == item.Path || strings.HasPrefix(other.Path, item.Path+"/") {
			delete(instance.items, id)
		}
	}
	instance.history = append([]receipt{rec}, instance.history...)
	instance.saveScan()
	if err := instance.persist("history.json", instance.history); err != nil {
		return errors.New("工作树已移动。恢复记录保存失败，请在废纸篓中检查")
	}
	return nil
}
