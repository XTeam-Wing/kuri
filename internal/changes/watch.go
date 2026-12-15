// Package changes tracks invalidations between local scans. It does not
// persist paths, open changed files, or authorize any cleanup action.
package changes

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	maxDirectories = 8192
	maxBytes       = 1 << 20
)

type stream interface {
	flush()
	stop()
}

// Watch has one scan consumer. Native callbacks never take the lifecycle
// lock: FlushSync and Stop can wait for a callback to finish.
type Watch struct {
	lifecycle  sync.Mutex
	stream     stream
	home, root string
	original   os.FileInfo

	mu           sync.Mutex
	dirty        map[string]struct{}
	bytes        int
	full, broken bool
}

// New starts watching before the first full scan. A failed registration is
// a functioning full-scan fallback, not an empty change set.
func New(home string) *Watch {
	w := &Watch{home: home, full: true}
	if home == "/" || !filepath.IsAbs(home) || filepath.Clean(home) != home {
		return w
	}
	root, err := filepath.EvalSymlinks(home)
	if err != nil || root == "/" {
		return w
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return w
	}
	w.root, w.original = root, info
	w.stream = start(w)
	return w
}

// StartBatch is the boundary BEFORE scanning, never after. Events occurring
// while a batch is processed remain queued for the following batch.
func (w *Watch) StartBatch() (dirty []string, full bool) {
	if w == nil {
		return nil, true
	}
	w.lifecycle.Lock()
	defer w.lifecycle.Unlock()
	if w.stream == nil {
		return nil, true
	}
	w.stream.flush()
	current, err := os.Stat(w.home)
	w.mu.Lock()
	if err != nil || !os.SameFile(w.original, current) {
		w.broken = true
	}
	full = w.full || w.broken
	ready := w.dirty
	w.full = false
	w.dirty = nil
	w.bytes = 0
	w.mu.Unlock()
	if full {
		return nil, true
	}
	dirty = make([]string, 0, len(ready))
	for path := range ready {
		dirty = append(dirty, path)
	}
	slices.Sort(dirty)
	return dirty, false
}

// Reset invalidates the next batch, e.g. after a cancelled or partial scan.
func (w *Watch) Reset() {
	if w == nil {
		return
	}
	w.lifecycle.Lock()
	defer w.lifecycle.Unlock()
	w.mu.Lock()
	w.invalidate()
	w.mu.Unlock()
}

func (w *Watch) Close() {
	if w == nil {
		return
	}
	w.lifecycle.Lock()
	defer w.lifecycle.Unlock()
	if w.stream != nil {
		w.stream.stop()
		w.stream = nil
	}
	w.mu.Lock()
	w.invalidate()
	w.mu.Unlock()
}

// The collector methods below run only with mu held.
func (w *Watch) invalidate() {
	w.full = true
	w.bytes = 0
	w.dirty = nil
}

func (w *Watch) add(path string, directory bool) {
	if w.full || w.broken {
		return
	}
	if path == "" || !filepath.IsAbs(path) || !utf8.ValidString(path) {
		w.invalidate()
		return
	}
	path = filepath.Clean(path)
	if !strings.HasPrefix(path, w.root+"/") && path != w.root {
		path = strings.TrimPrefix(path, "/System/Volumes/Data")
		if !strings.HasPrefix(path, w.root+"/") && path != w.root {
			w.invalidate()
			return
		}
	}
	// Keep file and directory events precise. Collapsing a database
	// write to ~/.codex would invalidate every sibling worktree.
	if path == w.root || (!directory && filepath.Dir(path) == w.root) {
		return
	}
	key := w.home + path[len(w.root):]
	if _, known := w.dirty[key]; known {
		return
	}
	if len(w.dirty) >= maxDirectories || w.bytes+len(key) > maxBytes {
		w.invalidate()
		return
	}
	if w.dirty == nil {
		w.dirty = make(map[string]struct{})
	}
	w.dirty[key] = struct{}{}
	w.bytes += len(key)
}
