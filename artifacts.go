package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"kuri/internal/advice"
)

// A plan lives in memory only. The server owns every file identity and path.
// A worktree review ticket can never authorize a file move or vice versa.
type artifactPlan struct {
	Ticket  string            `json:"ticket"`
	Files   []advice.Artifact `json:"files"`
	tree    advice.Item
	expires time.Time
}

var staleArtifacts = errors.New("产物清单已失效，请重新核对")

type artifactProgress struct {
	ticket   string
	Checked  int  `json:"checked"`
	Moved    int  `json:"moved"`
	Stopping bool `json:"stopping"`
}

func (instance *app) artifactProgress(ticket string, stop bool) (artifactProgress, error) {
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if !instance.busy || ticket == "" || instance.artifactRun.ticket != ticket {
		return artifactProgress{}, staleArtifacts
	}
	if stop {
		instance.artifactRun.Stopping = true
	}
	return instance.artifactRun, nil
}

func canReviewArtifacts(item advice.Item) bool {
	return item.Group == "worktree" && item.Action == "reveal" && item.Branch != "" &&
		item.ArtifactCount > 0 && item.ArtifactBytes > 0 && item.Active == "" &&
		(item.Profile == "manual" || item.Profile == "blocked")
}

func (instance *app) previewArtifacts(ctx context.Context, id string) (*artifactPlan, error) {
	instance.mu.Lock()
	tree := instance.items[id]
	revision := instance.generation
	locked := instance.busy || instance.last.Scanning
	instance.mu.Unlock()
	if locked {
		return nil, errors.New("请等待扫描或清理结束")
	}
	if !canReviewArtifacts(tree) {
		return nil, errors.New("没有可单独核对的产物，或工作树正在使用")
	}
	info, err := os.Lstat(tree.Path)
	if err != nil || !tree.SameDirectory(info) {
		return nil, staleArtifacts
	}
	files, err := advice.Artifacts(ctx, instance.home, tree)
	if err != nil || len(files) == 0 {
		return nil, errors.New("没有仍符合条件的文件，请重新扫描")
	}
	if err = instance.checkActivity(ctx, tree, tree.Path); err != nil {
		return nil, err
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if revision != instance.generation || instance.busy || instance.last.Scanning || !canReviewArtifacts(instance.items[id]) {
		return nil, staleArtifacts
	}
	plan := &artifactPlan{Ticket: randomID(), Files: files, tree: tree, expires: time.Now().Add(10 * time.Minute)}
	instance.artifactPlan = plan
	instance.pending = nil
	return plan, nil
}

func (instance *app) selectArtifacts(input request) (advice.Item, []advice.Artifact, error) {
	instance.mu.Lock()
	defer instance.mu.Unlock()
	p := instance.artifactPlan
	if p == nil || instance.busy || instance.last.Scanning || time.Now().After(p.expires) ||
		p.Ticket != input.Confirm || p.tree.ID != input.ID || p.tree.Path != input.Path ||
		!canReviewArtifacts(instance.items[input.ID]) || len(input.IDs) == 0 || len(input.IDs) > len(p.Files) {
		return advice.Item{}, nil, staleArtifacts
	}
	all := make(map[string]advice.Artifact, len(p.Files))
	for _, file := range p.Files {
		all[file.ID] = file
	}
	selected := make([]advice.Artifact, 0, len(input.IDs))
	for _, id := range input.IDs {
		file, ok := all[id]
		if !ok {
			return advice.Item{}, nil, errors.New("包含重复或不在本次清单中的文件")
		}
		delete(all, id)
		selected = append(selected, file)
	}
	instance.artifactPlan = nil
	instance.pending = nil
	instance.busy = true
	instance.artifactRun = artifactProgress{ticket: p.Ticket}
	return p.tree, selected, nil
}

// Recheck the checkout and the exact ignored file, even when the checkout
// is dirty. Never grant the containing directory ordinary trash eligibility.
func (instance *app) moveArtifacts(ctx context.Context, input request) (outcome, error) {
	out := outcome{Failed: []string{}}
	tree, selected, err := instance.selectArtifacts(input)
	if err != nil {
		return out, err
	}
	defer instance.release()
	for index, file := range selected {
		instance.mu.Lock()
		instance.artifactRun.Checked, instance.artifactRun.Moved = index, out.Moved
		stopping := instance.artifactRun.Stopping
		instance.mu.Unlock()
		if stopping || ctx.Err() != nil {
			out.Failed = append(out.Failed, fmt.Sprintf("已停止，剩余 %d 项未处理。", len(selected)-index))
			break
		}
		if err = instance.checkActivity(ctx, tree, tree.Path); err != nil {
			out.Failed = append(out.Failed, fmt.Sprintf("%s，已停止处理其余 %d 项。", err, len(selected)-index))
			break
		}
		if err = advice.RecheckArtifact(ctx, instance.home, tree, file); err != nil {
			out.Failed = append(out.Failed, file.Relative+" · 文件或仓库状态变化，已跳过")
			continue
		}
		if ctx.Err() != nil {
			break
		}
		path := filepath.Join(tree.Path, file.Relative)
		destination, err := instance.move(path)
		if err != nil {
			out.Failed = append(out.Failed, file.Relative+" · 未能移至废纸篓，请在访达中核对")
			continue
		}
		out.Moved++
		rec := receipt{ID: randomID(), Name: "工作树产物 · " + filepath.Base(path), Path: path, Destination: destination,
			Size: file.Size, Private: file.Private, When: time.Now().Unix(), Inode: file.Inode, Artifact: true}
		instance.mu.Lock()
		instance.history = append([]receipt{rec}, instance.history...)
		err = instance.persist("history.json", instance.history)
		// The parent is stale after a move. Invalidate it before the refresh,
		// including if the app closes before the next scan completes.
		if out.Moved == 1 {
			delete(instance.items, tree.ID)
			instance.last.Finished = 0
			instance.saveScan()
		}
		instance.mu.Unlock()
		if err != nil {
			out.Failed = append(out.Failed, "恢复记录保存失败，已停止处理。请在访达的废纸篓中核对。")
			break
		}
	}
	return out, nil
}
