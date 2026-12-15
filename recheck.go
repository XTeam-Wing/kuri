package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"kuri/internal/advice"
	"kuri/internal/contextinfo"
)

// A legacy or partial scan must never implicitly opt out of activity checks.
func eligible(item advice.Item) bool {
	if item.Active != "" || (item.Risk != "low" && item.Risk != "review") {
		return false
	}
	switch item.Profile {
	case "manual", "safe", "deep":
		return true
	}
	return false
}

// For e.g. packages/ui/node_modules, the execution context belongs to the
// enclosing physical checkout, not the package, a sibling or the main repo.
// The caller already validated the candidate with advice.Check/InspectTree.
func checkoutFor(home string, item advice.Item) (string, error) {
	if item.Group == "worktree" {
		return item.Path, nil
	}
	if filepath.Base(item.Path) != "node_modules" {
		return "", nil
	}
	rel, err := filepath.Rel(home, item.Path)
	if err == nil && filepath.IsLocal(rel) {
		for dir := filepath.Dir(item.Path); dir != home && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			meta, err := os.Lstat(filepath.Join(dir, ".git"))
			if os.IsNotExist(err) {
				continue
			}
			if err == nil && (meta.IsDir() || meta.Mode().IsRegular()) {
				return dir, nil
			}
			break
		}
	}
	return "", errors.New("无法确认项目根目录，请重新扫描")
}

// Recheck after potentially expensive filesystem scans, not once per batch.
// The model's explanation and the cached activity snapshot grant no access.
func (instance *app) recheck(ctx context.Context, item advice.Item) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !eligible(item) || instance.loadUsage == nil {
		return errors.New("保护状态不完整，请重新扫描")
	}
	root, err := checkoutFor(instance.home, item)
	if err != nil {
		return err
	}
	return instance.checkActivity(ctx, item, root)
}

func (instance *app) checkActivity(ctx context.Context, item advice.Item, root string) error {
	if instance.loadUsage == nil {
		return errors.New("无法检查进程占用，请重新扫描")
	}
	usage := instance.loadUsage(ctx, instance.home)
	if err := ctx.Err(); err != nil {
		return err
	}
	if reason := usage.Reason(item.Path); reason != "" {
		return errors.New(reason)
	}
	if root == "" {
		return nil
	}

	idx := contextinfo.Load(ctx, instance.home)
	if !idx.MetadataOK() {
		return errors.New("无法核实 Codex 会话状态，请稍后重试")
	}
	current := idx.Lookup(ctx, root, item.Branch)
	if err := ctx.Err(); err != nil {
		return err
	}
	if reason := current.Protection(time.Now()); reason != "" {
		return errors.New(reason)
	}
	// Main checkout dependencies may lack any prior context. Still check
	// current protections above, and only compare history for indexed roots.
	old := item.Context
	if old.Source != "" || old.Threads != 0 || old.LastActive != 0 || old.Pinned {
		if old.Threads != current.Threads || old.Pinned != current.Pinned || old.LastActive != current.LastActive || old.Commit != current.Commit {
			return errors.New("项目或关联会话已变化，请重新扫描")
		}
	}
	return nil
}
