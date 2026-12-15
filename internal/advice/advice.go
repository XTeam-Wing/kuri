// Package advice discovers rebuildable caches and read-only review candidates.
// It never moves or deletes a file.
package advice

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"kuri/internal/contextinfo"
	"kuri/internal/scan"
)

type Item struct {
	VolumeCreated int64               `json:"volumeCreated,omitempty"`
	Owner         string              `json:"owner,omitempty"`
	ManualAllowed bool                `json:"manualAllowed,omitempty"`
	TreeCheck     string              `json:"treeCheck,omitempty"`
	Ignored       int                 `json:"ignored,omitempty"`
	ArtifactCount int                 `json:"artifactCount,omitempty"`
	ArtifactBytes int64               `json:"artifactBytes,omitempty"`
	Device        int32               `json:"device,omitempty"`
	Inode         uint64              `json:"inode,omitempty"`
	Method        string              `json:"method,omitempty"`
	Context       contextinfo.Context `json:"context"`
	Files         int64               `json:"files"`
	Changed       int                 `json:"changed,omitempty"`
	Untracked     int                 `json:"untracked,omitempty"`
	Origin        string              `json:"origin,omitempty"`
	Project       string              `json:"project,omitempty"`
	Parts         [4]Part             `json:"parts"`
	Active        string              `json:"active,omitempty"`
	Profile       string              `json:"profile,omitempty"`
	Purpose       string              `json:"purpose,omitempty"`
	Impact        string              `json:"impact,omitempty"`
	Source        string              `json:"source,omitempty"`
	AI            string              `json:"ai,omitempty"`
	Provider      string              `json:"provider,omitempty"`
	AICache       string              `json:"aiCache,omitempty"`
	ID            string              `json:"id"`
	Name          string              `json:"name"`
	Path          string              `json:"path"`
	Group         string              `json:"group"`
	Icon          string              `json:"icon"`
	Size          int64               `json:"size"`
	Private       int64               `json:"private"`
	Unknown       int64               `json:"unknown"`
	Modified      int64               `json:"modified"`
	Action        string              `json:"action"`
	Score         int                 `json:"score"`
	Reason        string              `json:"reason"`
	Risk          string              `json:"risk"`
	Branch        string              `json:"branch,omitempty"`
}

type Part struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Private int64  `json:"private"`
}

func id(path string) string {
	d := sha256.Sum256([]byte(path))
	return fmt.Sprintf("%x", d[:16])
}

func available(home, path string) bool {
	rel, err := filepath.Rel(home, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) || filepath.Join(home, rel) != path {
		return false
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		home = filepath.Join(home, part)
		fi, err := os.Lstat(home)
		if err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

func validHome(home string) bool {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home || home == "/" {
		return false
	}
	for home != "/" {
		fi, err := os.Lstat(home)
		if err != nil || !fi.IsDir() {
			return false
		}
		home = filepath.Dir(home)
	}
	return true
}

func age(modified int64) int {
	if modified <= 0 {
		return 0
	}
	return max(0, int(time.Since(time.Unix(modified, 0))/(24*time.Hour)))
}

func fromEntry(e scan.Entry, name, group, icon string) Item {
	return Item{ID: id(e.Path), Name: name, Group: group, Icon: icon, Path: e.Path, Files: e.Files,
		Device: e.Device, Inode: e.Inode,
		Size: e.Size, Private: e.Private, Unknown: e.Unknown, Modified: e.Modified,
		Action: "reveal", Risk: "review"}
}

func (i Item) SameDirectory(info os.FileInfo) bool {
	if info == nil || !info.IsDir() || i.Inode == 0 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Dev == i.Device && st.Ino == i.Inode
}

func rank(i Item) int {
	// Shared APFS blocks are not guaranteed savings. A recent large directory
	// should rank below a similarly sized old cache.
	size := min(int64(35), i.Private/(128<<20)+i.Size/(1<<30))
	return min(100, 25+int(size)+min(40, age(i.Modified)))
}

func (i *Item) cache(rebuild bool, reason string) {
	i.Reason = reason
	if !rebuild {
		i.Risk = "keep"
		return
	}
	i.Action = "trash"
	i.Score = rank(*i)
	if age(i.Modified) >= 7 {
		i.Risk = "low"
	} else {
		i.Reason += " 最近有更新，建议空闲时处理。"
	}
}

var denied = errors.New("路径已变化或不在可移入废纸篓的范围内，请重新扫描")

// Check re-derives eligibility from the current filesystem. Client-supplied
// IDs, scores and labels alone never authorize a path.
func Check(ctx context.Context, home string, item Item) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validHome(home) || item.Action != "trash" || item.ID != id(item.Path) || !available(home, item.Path) {
		return denied
	}
	for _, c := range catalog() {
		if c.rebuild && item.Group == c.group && item.Path == filepath.Join(home, c.rel) {
			return nil
		}
	}
	if item.Group == "deps" && filepath.Base(item.Path) == "node_modules" {
		if root := projectRoot(home, item.Path); root != "" && rebuildable(ctx, root, item.Path) {
			return ctx.Err()
		}
	}
	return denied
}

// Discover keeps at most three scans in flight. Callbacks may run concurrently.
func Discover(ctx context.Context, home string, emit func(Item)) error {
	return walkCandidates(ctx, home, nil, emit)
}
func walkCandidates(ctx context.Context, home string, delta *batch, emit func(Item)) error {
	if !validHome(home) {
		return denied
	}
	lookup := contextinfo.Load(ctx, home)
	queue := make(chan func(), 6)
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			for job := range queue {
				if ctx.Err() != nil {
					return
				}
				job()
			}
		})
	}
	submit := func(job func()) bool {
		select {
		case <-ctx.Done():
			return false
		case queue <- job:
			return true
		}
	}
	publish := func(i Item) {
		if (i.Size > 0 || i.Group == "worktree") && ctx.Err() == nil {
			emit(i)
		}
	}
	list := catalog()
	for _, c := range list {
		p := filepath.Join(home, c.rel)
		if ctx.Err() != nil {
			break
		}
		if !available(home, p) {
			continue
		}
		if !submit(func() {
			delta.collect(ctx, lookup, p, false, false, publish, func(result func(Item)) {
				e, err := scan.Tree(ctx, p, 0)
				if err != nil || !e.Dir {
					return
				}
				i := fromEntry(e, c.name, c.group, c.icon)
				i.cache(c.rebuild, c.reason)
				if e.Errors > 0 {
					i.Action, i.Risk, i.Score, i.Reason = "reveal", "review", 0, "部分内容无法读取，请在访达中检查。"
				}
				result(i)
			})
		}) {
			break
		}
	}
	projects(ctx, home, func(path string, linked bool) bool {
		return submit(func() {
			delta.collect(ctx, lookup, path, true, linked, publish, func(result func(Item)) {
				inspect(ctx, home, path, linked, lookup, result)
			})
		})
	})
	if ctx.Err() == nil {
		remnants(ctx, home, publish)
	}
	close(queue)
	wg.Wait()
	return ctx.Err()
}
