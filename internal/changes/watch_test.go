package changes

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type fakeStream struct{ onFlush func() }

func (s fakeStream) flush() {
	if s.onFlush != nil {
		s.onFlush()
	}
}
func (s fakeStream) stop() {}

func testWatch(t *testing.T) *Watch {
	home := t.TempDir()
	info, err := os.Stat(home)
	if err != nil {
		t.Fatal(err)
	}
	return &Watch{home: home, root: home, original: info, stream: fakeStream{}, full: true}
}

func TestBatchBoundary(t *testing.T) {
	w := testWatch(t)
	defer w.Close()
	if _, full := w.StartBatch(); !full {
		t.Fatal("first batch was incremental")
	}
	deep := filepath.Join(w.home, "projects/repo/src")
	w.add(deep+"/example.go", false)
	w.add(deep+"/other.go", false)
	w.add(w.home+"/.history", false)
	// Including a callback delivered by flush must not deadlock.
	w.stream = fakeStream{onFlush: func() { w.mu.Lock(); defer w.mu.Unlock(); w.add(deep+"/renamed", true) }}
	dirty, full := w.StartBatch()
	if full || !slices.Equal(dirty, []string{deep + "/example.go", deep + "/other.go", deep + "/renamed"}) {
		t.Fatalf("unexpected batch %v %v", dirty, full)
	}
	w.stream = fakeStream{}
	if dirty, full := w.StartBatch(); full || len(dirty) > 0 {
		t.Fatalf("replayed changes %v", dirty)
	}
	w.add(deep, true)
	w.Reset()
	if dirty, full := w.StartBatch(); !full || len(dirty) > 0 {
		t.Fatal("cancelled scan must force full retry")
	}
	if _, full := w.StartBatch(); full {
		t.Fatal("reset did not clear")
	}
}

func TestInvalidOrOverflow(t *testing.T) {
	w := testWatch(t)
	defer w.Close()
	w.StartBatch()
	for _, input := range []string{"", "relative", w.home + "-sibling/data", "/elsewhere", w.home + "/\xff"} {
		w.add(input, true)
		if _, full := w.StartBatch(); !full {
			t.Fatal("unexpected path ignored")
		}
	}
	for n := 0; n <= maxDirectories; n++ {
		w.add(filepath.Join(w.home, strconv.Itoa(n)), true)
	}
	if !w.full || len(w.dirty) != 0 || w.bytes != 0 {
		t.Fatal("unbounded dirty set")
	}
	w.StartBatch()
	for n := 0; n < 2000; n++ {
		w.add(filepath.Join(w.home, strings.Repeat("x", 700), strconv.Itoa(n)), true)
	}
	if !w.full || w.bytes != 0 {
		t.Fatal("unbounded path storage")
	}
}

func TestUnavailableAndConcurrentClose(t *testing.T) {
	for _, home := range []string{"", "/", filepath.Join(t.TempDir(), "missing")} {
		w := New(home)
		for range 2 {
			if _, full := w.StartBatch(); !full {
				t.Fatal("unavailable stream trusted")
			}
		}
		w.Close()
	}
	w := testWatch(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { w.StartBatch(); w.Reset(); w.Close() })
	}
	wg.Wait()
	if _, full := w.StartBatch(); !full {
		t.Fatal("closed watcher trusted")
	}
}
