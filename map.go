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

const mapLimit = 16

type mapSnapshot struct {
	Root      scan.Entry `json:"root"`
	Done      bool       `json:"done"`
	Finished  int64      `json:"finished,omitempty"` // Unix seconds
	Total     int        `json:"total"`
	Completed int        `json:"completed"`
	Error     string     `json:"error"`
}

type mapJob struct {
	state   mapSnapshot
	cancel  context.CancelFunc
	touched time.Time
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
	e.Device, e.Inode = target.Dev, target.Ino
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

// Keep the most recently visited ancestor running while drilling down.
// Limit work to two traversals, even when navigating rapidly. Finished
// directories are retained in LRU order until an explicit refresh or cleanup.
func (instance *app) mapState(path string, refresh bool) (any, error) {
	if path == "" {
		path = instance.home
	}
	root, err := instance.localEntry(path)
	if err != nil || !root.Dir {
		return nil, errMapPath
	}
	instance.inspection.Lock()
	now := time.Now()
	var oldest, ancestor string
	evict := func(key string) {
		instance.trees[key].cancel()
		delete(instance.trees, key)
	}
	for key, job := range instance.trees {
		switch {
		case key == path:
			if refresh || job.state.Root.Device != root.Device || job.state.Root.Inode != root.Inode {
				evict(key)
			}
		case job.state.Done:
			if oldest == "" || job.touched.Before(instance.trees[oldest].touched) {
				oldest = key
			}
		case strings.HasPrefix(path, key+"/") && (ancestor == "" || job.touched.After(instance.trees[ancestor].touched)):
			if ancestor != "" {
				evict(ancestor)
			}
			ancestor = key
		default:
			evict(key)
		}
	}
	if job := instance.trees[path]; job != nil {
		job.touched = now
		state := job.state
		instance.inspection.Unlock()
		return state, nil
	}
	if len(instance.trees) >= mapLimit {
		evict(oldest)
	}
	ctx, cancel := context.WithCancel(instance.base)
	job := &mapJob{state: mapSnapshot{Root: root}, cancel: cancel, touched: now}
	instance.trees[path] = job
	instance.inspection.Unlock()

	first := make(chan struct{}, 1)
	go func() {
		defer cancel()
		publish := func(state mapSnapshot) {
			instance.inspection.Lock()
			if instance.trees[path] == job {
				if state.Done {
					state.Finished = time.Now().Unix()
				}
				job.state = state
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
