package gui

import (
	"context"
	"maps"
	"strings"
	"time"

	"kuri/internal/advice"
	"kuri/internal/assessment"
	"kuri/internal/engine"
)

// Each run owns a rollback snapshot. Until publication the UI may see new
// rows, but it keeps the previous explanation for existing items.
type scanRun struct {
	generation int
	started    time.Time
	previous   map[string]advice.Item
	docker     string
	dockerAge  time.Duration
}

func (a *app) startScan() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy || a.last.Scanning {
		return false
	}
	a.invalidateReviewLocked()
	a.clearMaps()
	a.resetOrganizer()
	a.generation++
	run := scanRun{
		generation: a.generation,
		started:    time.Now(),
		previous:   maps.Clone(a.items),
		docker:     a.last.Docker,
		dockerAge:  time.Since(a.dockerAt),
	}
	a.last.Scanning = true
	a.last.Started = run.started.Unix()
	a.last.Error = ""
	a.last.Docker = "正在读取本机容器"
	a.scanningItems = make(map[string]advice.Item, len(a.items))
	ctx, cancel := context.WithCancel(a.base)
	a.cancel = cancel
	go func() {
		defer cancel()
		a.scan(ctx, run)
	}()
	return true
}

func (a *app) invalidateReviewLocked() {
	if a.aiStop != nil {
		a.aiStop()
	}
	a.aiRevision++
	a.last.Analyzing = false
	a.last.CloudError = ""
	a.forcePlan = nil
	a.manual = nil
	a.pending = nil
	a.artifactPlan = nil
}

func (a *app) stopScan() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
}

func (a *app) scan(ctx context.Context, run scanRun) {
	emit := func(item advice.Item) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if ctx.Err() != nil || run.generation != a.generation {
			return
		}
		a.scanningItems[item.ID] = item
		if _, ok := run.previous[item.ID]; !ok {
			item.Profile = "blocked"
			item.Purpose, item.Impact = classify(item)
			a.items[item.ID] = item
		}
	}
	dirty, full := a.watch.StartBatch()
	reuseDocker := !full && run.dockerAge < 2*time.Minute && strings.Contains(run.docker, "个镜像")
	docker := make(chan string, 1)
	if reuseDocker {
		for _, old := range run.previous {
			if old.Group == "docker" {
				emit(old)
			}
		}
		docker <- run.docker
	} else {
		go func() { docker <- engine.Scan(ctx, a.home, emit) }()
	}
	reused, err := a.index.Refresh(ctx, a.home, dirty, full, emit)
	a.finishScan(ctx, run, <-docker, reuseDocker, reused, err)
}

func (a *app) finishScan(ctx context.Context, run scanRun, docker string, reuseDocker bool, reused int, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if run.generation != a.generation {
		return
	}
	fresh := a.scanningItems
	a.scanningItems = nil
	a.last.Scanning = false
	a.cancel = nil
	if ctx.Err() != nil {
		a.watch.Reset()
		a.items = run.previous
		a.last.Error = "扫描已停止，已恢复上次结果"
		a.last.Docker = run.docker
		return
	}
	a.last.Docker = docker
	if !reuseDocker {
		a.dockerAt = time.Now()
	}
	if err != nil {
		a.watch.Reset()
		a.last.Error = "部分目录无法访问，只显示已核实的结果"
	}
	for id, raw := range fresh {
		prev, known := run.previous[id]
		if known {
			retainSpecificHint(&raw, prev)
		}
		item := annotate(raw, time.Now())
		item.ManualAllowed = advice.ManualAllowedAt(a.home, item)
		clearSummary(&item)
		if known && assessment.Matches(prev, item) {
			item.AI, item.Provider, item.Method, item.AICache = prev.AI, prev.Provider, prev.Method, prev.AICache
		}
		fresh[id] = item
	}
	a.items = fresh
	a.last.Schema = snapshotSchema
	a.last.Reused = reused
	a.last.Duration = time.Since(run.started).Milliseconds()
	a.last.Finished = time.Now().Unix()
	a.resetOrganizer()
	a.saveScan()
}
