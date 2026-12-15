package advice

import (
	"context"
	"kuri/internal/contextinfo"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type sample struct {
	root   os.FileInfo
	stamp  time.Time
	common string
	items  []Item
}

type Index struct {
	mu    sync.Mutex
	saved map[string]sample
}

type batch struct {
	changed  []string
	previous map[string]sample
	fresh    map[string]sample
	reused   atomic.Int64
	mu       sync.Mutex
}

func (index *Index) Refresh(ctx context.Context, home string, dirty []string, full bool, emit func(Item)) (int, error) {
	index.mu.Lock()
	defer index.mu.Unlock()
	job := &batch{previous: index.saved, fresh: map[string]sample{}}
	if full {
		job.previous = nil
	}
	for _, dir := range dirty {
		job.changed = append(job.changed, strings.ToLower(filepath.Clean(dir)))
	}
	err := walkCandidates(ctx, home, job, emit)
	if err != nil {
		index.saved = nil
	} else {
		index.saved = job.fresh
	}
	return int(job.reused.Load()), err
}

func (job *batch) dirty(root string) bool {
	if root == "" {
		return false
	}
	root = strings.ToLower(root)
	for _, path := range job.changed {
		if root == path || strings.HasPrefix(path, root+"/") || strings.HasPrefix(root, path+"/") {
			return true
		}
	}
	return false
}

func (job *batch) collect(ctx context.Context, lookup *contextinfo.Index, root string, gitRepo, linked bool, emit func(Item), measure func(func(Item))) {
	if job == nil {
		measure(emit)
		return
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return
	}
	prior, exists := job.previous[root]
	if exists && time.Since(prior.stamp) < 10*time.Minute && os.SameFile(info, prior.root) && info.ModTime() == prior.root.ModTime() && !job.dirty(root) && !job.dirty(prior.common) {
		var task contextinfo.Context
		if gitRepo {
			task = lookup.Lookup(ctx, root, "")
		}
		for _, item := range prior.items {
			if gitRepo {
				item.Context = task
			}
			emit(item)
			job.reused.Add(1)
		}
		job.mu.Lock()
		job.fresh[root] = prior
		job.mu.Unlock()
		return
	}
	next := sample{root: info, stamp: time.Now()}
	if gitRepo {
		if linked {
			next.common, _ = git(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
		} else {
			next.common = filepath.Join(root, ".git")
		}
	}
	measure(func(item Item) { next.items = append(next.items, item); emit(item) })
	if len(next.items) == 0 || ctx.Err() != nil || gitRepo && next.common == "" {
		return
	}
	job.mu.Lock()
	job.fresh[root] = next
	job.mu.Unlock()
}
