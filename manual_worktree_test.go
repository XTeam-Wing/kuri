//go:build darwin

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"kuri/internal/advice"
)

// A merged checkout can still have many ignored outputs. Only an explicit
// force review may remove this whole checkout, and its branch must survive.
func TestManualMergedWorktreeWithSixteenIgnoredFiles(t *testing.T) {
	a, original := worktreeFixture(t)
	main := filepath.Join(a.home, "Code", "main")
	if err := os.WriteFile(filepath.Join(main, ".git", "info", "exclude"), []byte("*.tmp\n"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-12 * 24 * time.Hour)
	for i := range 16 {
		p := filepath.Join(original.Path, fmt.Sprintf("result-%02d.tmp", i))
		if err := os.WriteFile(p, []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(original.Path, old, old); err != nil {
		t.Fatal(err)
	}
	var tree advice.Item
	if err := advice.Discover(t.Context(), a.home, func(item advice.Item) {
		if item.Path == original.Path {
			tree = annotate(item, time.Now())
		}
	}); err != nil {
		t.Fatal(err)
	}
	if tree.ID != original.ID || tree.TreeCheck != "ignored" || tree.Ignored != 16 || tree.Changed != 0 || tree.Untracked != 0 {
		t.Fatalf("expected a merged, clean checkout with sixteen ignored outputs, got %+v", tree)
	}
	a.items[tree.ID] = tree
	plan, err := a.prepareReview(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Rows) != 1 || plan.Rows[0].ItemID != tree.ID || !plan.Rows[0].Force || plan.Rows[0].Selected {
		t.Fatalf("expected an unchecked manual choice on the automatic review page: %+v", plan.Rows)
	}
	review, err := advice.InspectTree(t.Context(), a.home, tree)
	if err != nil || review.Movable || review.Count != 16 || review.Head == "" {
		t.Fatalf("unexpected ordinary review: %+v %v", review, err)
	}
	q := forceSelection(t, a, tree)
	if _, err := os.Stat(filepath.Join(tree.Path, "result-00.tmp")); err != nil {
		t.Fatal("preview changed the checkout")
	}
	result, err := a.forceDelete(t.Context(), q)
	if err != nil || result.Moved != 1 || len(result.Failed) != 0 {
		t.Fatalf("manual removal failed: %+v %v", result, err)
	}
	if _, err := os.Lstat(tree.Path); !os.IsNotExist(err) {
		t.Fatal("linked checkout still exists")
	}
	cmd := exec.CommandContext(t.Context(), "/usr/bin/git", "rev-parse", "refs/heads/feature", "HEAD")
	cmd.Dir = main
	cmd.Env = []string{"HOME=" + a.home, "PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL="}
	if refs, err := cmd.Output(); err != nil || string(refs) != review.Head+"\n"+review.Head+"\n" {
		t.Fatal("branch or primary checkout changed")
	}
}
