package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"kuri/internal/desktop"
	"kuri/internal/scan"
)

type mapSnapshot struct {
	Root      scan.Entry `json:"root"`
	Done      bool       `json:"done"`
	Total     int        `json:"total"`
	Completed int        `json:"completed"`
	Error     string     `json:"error"`
}

type mapJob struct {
	state    mapSnapshot
	cancel   context.CancelFunc
	finished time.Time
}

var errMapPath = errors.New("仅支持用户主目录内的本地文件和目录，请避开链接、挂载点和云端占位项")

func (instance *app) localEntry(path string) (scan.Entry, error) {
	home := instance.home
	if home == "/" || !filepath.IsAbs(home) || filepath.Clean(home) != home ||
		filepath.Clean(path) != path || (path != home && !strings.HasPrefix(path, home+"/")) {
		return scan.Entry{}, errMapPath
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(path, home+"/"), "/")
	if strings.EqualFold(first, "Kiri") {
		return scan.Entry{}, errMapPath
	}
	// Metadata rejects a non-local mount before stat and validates each path
	// component without following symlinks. Also exclude local nested volumes.
	e, err := scan.Metadata(path)
	if err != nil {
		return scan.Entry{}, errMapPath
	}
	var parent, target syscall.Stat_t
	if syscall.Lstat(home, &parent) != nil || syscall.Lstat(path, &target) != nil ||
		parent.Dev != target.Dev || target.Mode&syscall.S_IFMT == syscall.S_IFLNK {
		return scan.Entry{}, errMapPath
	}
	return e, nil
}

func (instance *app) reveal(input request) error {
	path := input.Path
	if input.ID != "" {
		instance.mu.Lock()
		item, ok := instance.items[input.ID]
		instance.mu.Unlock()
		if !ok || (path != "" && path != item.Path) {
			return errMapPath
		}
		path = item.Path
	}
	e, err := instance.localEntry(path)
	if err != nil {
		return err
	}
	return desktop.Reveal(e.Path)
}

// Keep privacy-protected folder labels visible without requesting access.
// An explicit drill-down authorizes only the selected root, not nested
// protected folders. Scan still excludes mounts and dataless placeholders.
func deferredFolder(home string) func(string) bool {
	deferred := make(map[string]bool)
	for _, rel := range []string{
		"Desktop", "Documents", "Downloads", "Pictures", "Music", "Movies", ".Trash",
		"Library/Mail", "Library/Calendars", "Library/Messages", "Library/Safari",
		"Library/CloudStorage", "Library/Mobile Documents", "Library/Photos",
		"Library/Containers", "Library/Group Containers", "Library/Accounts",
		"Library/PersonalizationPortrait", "Library/Assistant", "Library/HomeKit",
		"Library/Application Support/AddressBook", "Library/Application Support/MobileSync",
		"Library/Application Support/com.apple.TCC", "Library/Application Support/CallHistoryDB",
		"Library/Application Support/CallHistoryTransactions", "Library/Application Support/Knowledge",
		"Library/Application Support/CloudDocs", "Library/Application Support/FileProvider",
	} {
		deferred[filepath.Join(home, rel)] = true
	}
	return func(path string) bool { return deferred[path] }
}

func (instance *app) clearMaps() {
	instance.inspection.Lock()
	defer instance.inspection.Unlock()
	for path, job := range instance.trees {
		job.cancel()
		delete(instance.trees, path)
	}
}

// One map can be visible at a time. Browsing elsewhere cancels stale work,
// while completed maps remain available for back/forward navigation.
func (instance *app) mapState(path string, refresh bool) (any, error) {
	if path == "" {
		path = instance.home
	}
	root, err := instance.localEntry(path)
	if err != nil || !root.Dir {
		return nil, errMapPath
	}
	instance.inspection.Lock()
	var oldest string
	for key, job := range instance.trees {
		if (!job.state.Done && key != path) ||
			(job.state.Done && (time.Since(job.finished) >= 10*time.Minute || (refresh && key == path))) {
			job.cancel()
			delete(instance.trees, key)
		} else if oldest == "" || job.finished.Before(instance.trees[oldest].finished) {
			oldest = key
		}
	}
	if job := instance.trees[path]; job != nil {
		state := job.state
		instance.inspection.Unlock()
		return state, nil
	}
	if len(instance.trees) >= 16 {
		instance.trees[oldest].cancel()
		delete(instance.trees, oldest)
	}
	ctx, cancel := context.WithCancel(instance.base)
	job := &mapJob{state: mapSnapshot{Root: root}, cancel: cancel}
	instance.trees[path] = job
	instance.inspection.Unlock()

	first := make(chan struct{}, 1)
	go func() {
		defer cancel()
		publish := func(state mapSnapshot) {
			instance.inspection.Lock()
			if instance.trees[path] == job {
				job.state = state
				if state.Done {
					job.finished = time.Now()
				}
			}
			instance.inspection.Unlock()
			select {
			case first <- struct{}{}:
			default:
			}
		}
		total := 0
		e, err := scan.Stream(ctx, path, deferredFolder(instance.home), func(entry scan.Entry, n, completed int) {
			total = n
			publish(mapSnapshot{Root: entry, Total: n, Completed: completed})
		})
		state := mapSnapshot{Root: e, Total: total, Completed: total, Done: true}
		if err != nil {
			state.Error = "目录无法读取或扫描已停止"
			if e.Path == "" {
				state.Root = root
			}
		}
		publish(state)
	}()
	// Most directories can return their names on the first request. Never
	// block a request on enumerating an exceptionally large folder.
	select {
	case <-first:
	case <-ctx.Done():
	case <-time.After(60 * time.Millisecond):
	}
	instance.inspection.Lock()
	defer instance.inspection.Unlock()
	return job.state, nil
}
