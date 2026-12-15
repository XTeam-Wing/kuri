//go:build darwin && cgo

package changes

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestLostOrChangedRoot(t *testing.T) {
	w := testWatch(t)
	defer w.Close()
	w.StartBatch()
	for _, f := range []uint32{0, 1, 2, 4, 8, 64, 128, dropped | directory} {
		if w.accept(f) {
			t.Fatal("accepted unreliable event")
		}
		if _, full := w.StartBatch(); !full {
			t.Fatal("lost event must force full scan")
		}
	}
	if !w.accept(directory) || !w.accept(leaf) {
		t.Fatal("ignored ordinary event")
	}
	w.accept(rootChanged)
	for range 2 {
		if _, full := w.StartBatch(); !full {
			t.Fatal("root change must invalidate stream")
		}
	}
}

func TestLiveConcurrentStop(t *testing.T) {
	home := t.TempDir()
	w := New(home)
	defer w.Close()
	w.StartBatch()
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 12 {
			if err := os.WriteFile(filepath.Join(home, "ephemeral"), []byte("temp"), 0600); err != nil {
				t.Error(err)
				return
			}
		}
	})
	wg.Go(func() { w.StartBatch() })
	wg.Go(w.Close)
	wg.Go(w.Reset)
	wg.Wait()
	if _, full := w.StartBatch(); !full {
		t.Fatal("watch trusted events after shutdown")
	}
}

// Measures the fixed cost of an idle incremental batch, independently of the
// size of any user's caches. End-to-end scan savings depend on the consumer.
func BenchmarkIdleBoundary(b *testing.B) {
	w := New(b.TempDir())
	defer w.Close()
	if w.stream == nil {
		b.Fatal("FSEvents unavailable")
	}
	w.StartBatch()
	b.ResetTimer()
	for range b.N {
		if dirty, full := w.StartBatch(); full || len(dirty) > 0 {
			b.Fatal("unexpected changes in idle fixture")
		}
	}
}

func TestLiveDirectoryChanges(t *testing.T) {
	home := t.TempDir()
	deep := filepath.Join(home, "projects", "repo", "src", "nested")
	if err := os.MkdirAll(deep, 0700); err != nil {
		t.Fatal(err)
	}
	w := New(home)
	defer w.Close()
	if w.stream == nil {
		t.Fatal("FSEvents unavailable")
	}
	if _, full := w.StartBatch(); !full {
		t.Fatal("first scan must be full")
	}
	check := func(expected ...string) {
		t.Helper()
		// The kernel may deliver a just-completed write after FlushSync,
		// and the two names of a rename can arrive in different batches.
		deadline := time.Now().Add(2 * time.Second)
		var seen []string
		for {
			dirty, full := w.StartBatch()
			if full {
				t.Fatal("unexpected full scan")
			}
			if slices.Contains(dirty, home) {
				t.Fatal("invalidated entire home")
			}
			seen = append(seen, dirty...)
			missing := slices.IndexFunc(expected, func(p string) bool { return !slices.Contains(seen, p) })
			if missing < 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing %s in %v", expected[missing], seen)
			}
		}
	}
	file := filepath.Join(deep, "sample.txt")
	if err := os.WriteFile(file, []byte("example"), 0600); err != nil {
		t.Fatal(err)
	}
	check(file)
	if err := os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	check(file)
	before, after := filepath.Join(deep, "before"), filepath.Join(deep, "after")
	if err := os.Mkdir(before, 0700); err != nil {
		t.Fatal(err)
	}
	check(before)
	if err := os.Rename(before, after); err != nil {
		t.Fatal(err)
	}
	check(before, after)
	if err := os.Remove(after); err != nil {
		t.Fatal(err)
	}
	check(after)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	check(file)
	w.Reset()
	if _, full := w.StartBatch(); !full {
		t.Fatal("expected full after cancellation")
	}
	w.Close()
	if _, full := w.StartBatch(); !full {
		t.Fatal("expected full after close")
	}
}
