//go:build darwin

package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuri/internal/advice"
)

// Set KURI_TEST_BULK_ARCHIVES=90 to exercise a full batch with a real Git
// recheck per archive. Keep the default CI run small.
func TestBulkArtifactOpenArchives(t *testing.T) {
	count := 3
	if os.Getenv("KURI_TEST_BULK_ARCHIVES") == "90" {
		count = 90
	}
	a, initial := worktreeFixture(t)
	main := filepath.Join(a.home, "Code", "main")
	refs := func() string {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", "worktree", "list", "--porcelain")
		cmd.Dir = main
		cmd.Env = []string{"HOME=" + a.home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "PATH=/usr/bin:/bin", "GIT_ALLOW_PROTOCOL="}
		data, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := refs()
	if !strings.Contains(before, "worktree "+initial.Path+"\n") || !strings.Contains(before, "branch refs/heads/feature\n") {
		t.Fatal("missing linked checkout")
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(initial.Path, ".local", "bundles")
	must(os.MkdirAll(dir, 0700))
	keep := map[string]string{
		filepath.Join(initial.Path, ".gitignore"): "/.local/\n",
		filepath.Join(initial.Path, "edit.go"):    "uncommitted source",
		filepath.Join(dir, "notes.md"):            "not an archive",
		filepath.Join(main, "retain.go"):          "keep main checkout",
	}
	for path, data := range keep {
		must(os.WriteFile(path, []byte(data), 0600))
	}
	hold := func(path string) {
		t.Helper()
		f, err := os.Open(path)
		must(err)
		t.Cleanup(func() { f.Close() })
	}
	hold(filepath.Join(dir, "notes.md"))
	hold(filepath.Join(initial.Path, "edit.go"))
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	entry, err := writer.CreateHeader(&zip.FileHeader{Name: "fixture", Method: zip.Store})
	must(err)
	_, err = entry.Write(bytes.Repeat([]byte{'x'}, 1<<20))
	must(err)
	must(writer.Close())
	old := time.Now().Add(-14 * 24 * time.Hour)
	paths := make(map[string]bool, count)
	for n := range count {
		path := filepath.Join(dir, fmt.Sprintf("bundle-%03d.zip", n))
		must(os.WriteFile(path, buf.Bytes(), 0600))
		must(os.Chtimes(path, old, old))
		hold(path)
		paths[path] = true
	}

	start := time.Now()
	var tree advice.Item
	must(advice.Discover(t.Context(), a.home, func(i advice.Item) {
		if i.ID == initial.ID {
			tree = annotate(i, time.Now())
		}
	}))
	if tree.ArtifactCount != count || tree.Untracked == 0 {
		t.Fatalf("detected %d archives, %d untracked", tree.ArtifactCount, tree.Untracked)
	}
	a.items[tree.ID] = tree
	scanned := time.Now()
	plan, err := a.prepareReview(t.Context())
	must(err)
	q := request{Name: "permanent", Confirm: plan.Ticket}
	for _, row := range plan.Rows {
		if row.Kind != "artifact" {
			continue
		}
		if row.ItemID != tree.ID || row.Tag != "压缩包" || !paths[row.Path] || row.Selected {
			t.Fatal("incorrect scope or preselection")
		}
		q.IDs = append(q.IDs, row.ID)
	}
	if len(q.IDs) != count {
		t.Fatalf("review only included %d of %d archives", len(q.IDs), count)
	}
	reviewed := time.Now()
	out, err := a.moveAuto(t.Context(), q)
	must(err)
	t.Logf("archives=%d moved=%d failures=%d scan=%s review=%s execution=%s", count, out.Moved, len(out.Failed), scanned.Sub(start), reviewed.Sub(scanned), time.Since(reviewed))
	if out.Moved != count || len(out.Failed) != 0 || len(a.history) != count {
		t.Fatalf("incomplete deletion: %+v", out)
	}
	for _, r := range a.history {
		if !paths[r.Path] || !r.Permanent || !r.Artifact || r.Destination != "" {
			t.Fatal("incorrect receipt")
		}
		if _, err := os.Lstat(r.Path); !os.IsNotExist(err) {
			t.Fatal("archive path still exists")
		}
		delete(paths, r.Path)
	}
	if len(paths) != 0 || refs() != before {
		t.Fatal("missing receipt or Git registration changed")
	}
	for path, want := range keep {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("unselected file changed: %s", filepath.Base(path))
		}
	}
}
