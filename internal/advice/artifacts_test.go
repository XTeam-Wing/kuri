package advice

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func artifactFixture(t *testing.T) (treeFixture, Item) {
	t.Helper()
	f := newTreeFixture(t)
	t.Setenv("HOME", f.home)
	file(t, filepath.Join(f.tree, ".gitignore"), "/.local/\n")
	fi, err := os.Lstat(f.tree)
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	return f, Item{ID: id(f.tree), Group: "worktree", Action: "reveal", Risk: "keep", Path: f.tree, Device: st.Dev, Inode: st.Ino}
}

func artifactFile(t *testing.T, tree, name string, size int) string {
	t.Helper()
	path := filepath.Join(tree, ".local", name)
	file(t, path, strings.Repeat("x", size))
	old := time.Now().Add(-96 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestArtifactTypes(t *testing.T) {
	for _, ext := range []string{"ndjson", "jsonl", "gz", "xz", "zip", "bz2", "zst", "tar", "tgz", "tar.gz", "deb", "whl", "rpm", "log", "part"} {
		if kind, reason := artifactType(".local/reports/run." + ext); kind == "" || reason == "" {
			t.Errorf("missed %s", ext)
		}
	}
	for _, n := range []string{".hidden.log", "backup.zip", "archive.sql.gz", "user.db.zip", "source.tar.gz", "project.config.log", "key.pem.gz", "auth.jsonl", "build.env.part", "test.go.gz", "code.py.zip", "trivy.db", "trivy.db.gz", "reports.txt", "settings.toml.gz", "keys.zip", "id_rsa.zip", "token.tar", "local\u202egol.zip", "bad\nlog.zip", "备份.zip"} {
		if kind, _ := artifactType(".local/" + n); kind != "" {
			t.Errorf("accepted %q", n)
		}
	}
}

func TestArtifactDiscoveryAndRecheck(t *testing.T) {
	f, tree := artifactFixture(t)
	// Both a tracked edit and untracked source must be left alone.
	file(t, filepath.Join(f.tree, "package.json"), "{ }")
	file(t, filepath.Join(f.tree, "untracked.go"), "package sample")
	p := artifactFile(t, f.tree, "reports/test records.jsonl", 1<<20)
	artifactFile(t, f.tree, "trivy-cache/db/trivy.db", 2<<20)
	artifactFile(t, f.tree, "tiny.log", 1234)
	for _, name := range []string{"node_modules/sample/pkg.zip", "vendor/pkg.zip", ".hidden/pkg.zip", "backup/pkg.zip", "private/pkg.zip", "config/pkg.zip", "nested/pkg.zip", "other/trivy.db", "sensitive.log"} {
		artifactFile(t, f.tree, name, 1<<20)
	}
	file(t, filepath.Join(f.tree, ".local/nested/.git"), "fixture")
	linked := artifactFile(t, f.tree, "hard.log", 1<<20)
	if err := os.Link(linked, filepath.Join(f.tree, "external.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p, filepath.Join(f.tree, ".local/sym.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(p), filepath.Join(f.tree, ".local/alias")); err != nil {
		t.Fatal(err)
	}
	file(t, filepath.Join(f.tree, ".local/fresh.zip"), strings.Repeat("x", 1<<20))
	list, err := Artifacts(t.Context(), f.home, tree)
	if err != nil || len(list) != 2 || list[0].Kind != "工具缓存" || list[1].Relative != ".local/reports/test records.jsonl" ||
		list[0].Private <= list[1].Private || list[1].Size != 1<<20 || list[1].Private <= 0 {
		t.Fatalf("unexpected artifacts: %+v, %v", list, err)
	}
	for _, a := range list {
		if err := RecheckArtifact(t.Context(), f.home, tree, a); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]any
		if err := json.Unmarshal(encoded, &raw); err != nil || len(raw) != 7 || strings.Contains(string(encoded), f.home) {
			t.Fatal("artifact identity leaked")
		}
		var forged Artifact
		if err := json.Unmarshal(encoded, &forged); err != nil {
			t.Fatal(err)
		}
		if RecheckArtifact(t.Context(), f.home, tree, forged) == nil {
			t.Fatal("JSON alone authorized file")
		}
	}
	bad := list[1]
	bad.Relative = ".local/../untracked.go"
	bad.ID = id(filepath.Join(f.tree, bad.Relative))
	if RecheckArtifact(t.Context(), f.home, tree, bad) == nil {
		t.Fatal("accepted traversal")
	}
	old := time.Unix(0, list[1].ModifiedNS)
	if err := os.Rename(p, p+".old"); err != nil {
		t.Fatal(err)
	}
	artifactFile(t, f.tree, "reports/test records.jsonl", 1<<20)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	if RecheckArtifact(t.Context(), f.home, tree, list[1]) == nil {
		t.Fatal("accepted replaced inode")
	}
}

func TestArtifactGitAndPathChanges(t *testing.T) {
	for _, mode := range []string{"not ignored", "partial ignore", "tracked", "staged deletion", "locked", "nested", "hardlink", "parent symlink", "modified ns", "different head", "forged tree"} {
		t.Run(mode, func(t *testing.T) {
			f, tree := artifactFixture(t)
			p := artifactFile(t, f.tree, "downloads/bundle.tar.gz", 1<<20)
			list, err := Artifacts(t.Context(), f.home, tree)
			if err != nil || len(list) != 1 {
				t.Fatalf("no candidate %+v %v", list, err)
			}
			switch mode {
			case "not ignored":
				file(t, filepath.Join(f.tree, ".gitignore"), "*.log\n")
			case "partial ignore":
				file(t, filepath.Join(f.tree, ".gitignore"), ".local/*\n")
			case "tracked", "staged deletion":
				file(t, filepath.Join(f.tree, ".local/manifest"), "tracked")
				gitFixture(t, f.tree, "add", "-f", ".local/manifest")
				if mode == "staged deletion" {
					gitFixture(t, f.tree, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture")
					gitFixture(t, f.tree, "rm", "--cached", ".local/manifest")
				}
			case "locked":
				gitFixture(t, f.main, "worktree", "lock", f.tree)
			case "nested":
				file(t, filepath.Join(filepath.Dir(p), ".git"), "fixture")
			case "hardlink":
				if err := os.Link(p, filepath.Join(f.tree, "outside")); err != nil {
					t.Fatal(err)
				}
			case "parent symlink":
				dir := filepath.Dir(p)
				away := filepath.Join(f.home, "away")
				if err := os.Rename(dir, away); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(away, dir); err != nil {
					t.Fatal(err)
				}
			case "modified ns":
				stamp := time.Unix(0, list[0].ModifiedNS+1)
				if err := os.Chtimes(p, stamp, stamp); err != nil {
					t.Fatal(err)
				}
			case "different head":
				gitFixture(t, f.tree, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "new head")
			case "forged tree":
				tree.ID = "forged"
			}
			if RecheckArtifact(t.Context(), f.home, tree, list[0]) == nil {
				t.Fatal("stale file accepted")
			}
			if mode != "modified ns" && mode != "different head" {
				if got, err := Artifacts(t.Context(), f.home, tree); err != nil || len(got) != 0 {
					t.Fatalf("ineligible: %v, %v", got, err)
				}
			}
		})
	}
}

func TestArtifactMainAndUnregistered(t *testing.T) {
	f, tree := artifactFixture(t)
	for _, path := range []string{f.main, filepath.Join(f.home, "Code", "copy")} {
		file(t, filepath.Join(path, ".gitignore"), "/.local/\n")
		artifactFile(t, path, "result.ndjson", 1<<20)
		if path != f.main {
			admin, err := git(t.Context(), f.tree, "rev-parse", "--absolute-git-dir")
			if err != nil {
				t.Fatal(err)
			}
			file(t, filepath.Join(path, ".git"), "gitdir: "+admin+"\n")
		}
		tree.Path, tree.ID, tree.Inode = path, id(path), 0
		if got, err := Artifacts(t.Context(), f.home, tree); err != nil || len(got) != 0 {
			t.Fatal("ineligible checkout accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Artifacts(ctx, f.home, tree); !errors.Is(err, context.Canceled) {
		t.Fatal("did not stop")
	}
	if err := RecheckArtifact(ctx, f.home, tree, Artifact{}); !errors.Is(err, context.Canceled) {
		t.Fatal("did not stop")
	}
}

func TestArtifactSharedBlocks(t *testing.T) {
	f, tree := artifactFixture(t)
	p := artifactFile(t, f.tree, "shared.zip", 1<<20)
	if err := exec.Command("/bin/cp", "-c", p, filepath.Join(f.tree, "copy")).Run(); err != nil {
		t.Skip("clone copies unavailable")
	}
	if got, err := Artifacts(t.Context(), f.home, tree); err != nil || len(got) > 0 {
		t.Fatalf("fully shared blocks accepted: %v %v", got, err)
	}
}

func TestArtifactRegisteredNestedTree(t *testing.T) {
	f, tree := artifactFixture(t)
	nested := filepath.Join(f.tree, ".local", "nested example")
	gitFixture(t, f.main, "worktree", "add", "-q", "--detach", nested)
	artifactFile(t, f.tree, "nested example/deep/inside.zip", 1<<20)
	artifactFile(t, f.tree, "nested example-copy/outside.log", 1<<20)
	assertScope := func() {
		t.Helper()
		if _, _, err := registered(t.Context(), f.home, f.tree); err == nil {
			t.Fatal("whole-tree move must still reject nested registrations")
		}
		list, err := Artifacts(t.Context(), f.home, tree)
		if err != nil || len(list) != 1 || list[0].Relative != ".local/nested example-copy/outside.log" {
			t.Fatalf("wrong nested boundary: %+v %v", list, err)
		}
		if err := RecheckArtifact(t.Context(), f.home, tree, list[0]); err != nil {
			t.Fatal(err)
		}
	}
	assertScope()
	// Losing the nested checkout marker must not make its files eligible.
	if err := os.Rename(filepath.Join(nested, ".git"), filepath.Join(f.home, "saved-marker")); err != nil {
		t.Fatal(err)
	}
	assertScope()
}

func TestArtifactNewRegistrationAfterPreview(t *testing.T) {
	f, tree := artifactFixture(t)
	artifactFile(t, f.tree, "reports/results/archive.zip", 1<<20)
	list, err := Artifacts(t.Context(), f.home, tree)
	if err != nil || len(list) != 1 {
		t.Fatalf("expected a preview: %+v %v", list, err)
	}
	// Restore the very same directories and file inodes after registering a
	// nested worktree. Only its registration, not a .git marker, remains.
	root := filepath.Join(f.tree, ".local", "reports")
	saved := filepath.Join(f.home, "original")
	if err := os.Rename(root, saved); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, f.main, "worktree", "add", "-q", "--detach", root)
	if err := os.Rename(root, filepath.Join(f.home, "checkout")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, root); err != nil {
		t.Fatal(err)
	}
	if err := RecheckArtifact(t.Context(), f.home, tree, list[0]); err == nil {
		t.Fatal("stale preview accepted after new registration")
	}
	if got, err := Artifacts(t.Context(), f.home, tree); err != nil || len(got) != 0 {
		t.Fatalf("registered subtree visible: %v %v", got, err)
	}
}

func TestArtifactLocalSpelling(t *testing.T) {
	for _, mode := range []string{"directory", "index", "head"} {
		t.Run(mode, func(t *testing.T) {
			f, tree := artifactFixture(t)
			artifactFile(t, f.tree, "build/result.zip", 1<<20)
			list, err := Artifacts(t.Context(), f.home, tree)
			if err != nil || len(list) != 1 {
				t.Fatalf("expected a preview: %v %v", list, err)
			}
			if mode == "directory" {
				tmp := filepath.Join(f.tree, "rename-temp")
				if err := os.Rename(filepath.Join(f.tree, ".local"), tmp); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(tmp, filepath.Join(f.tree, ".LoCaL")); err != nil {
					t.Fatal(err)
				}
				if exactLocal(t.Context(), f.tree) {
					t.Fatal("accepted aliased spelling")
				}
			} else {
				// Insert an index-only entry so this works on both case-sensitive
				// and case-insensitive disks without changing the actual .local.
				gitFixture(t, f.tree, "config", "core.ignorecase", "false")
				blob, err := git(t.Context(), f.tree, "rev-parse", "HEAD:package.json")
				if err != nil {
					t.Fatal(err)
				}
				gitFixture(t, f.tree, "update-index", "--add", "--cacheinfo", "100644,"+blob+",.LoCaL/manifest")
				if mode == "head" {
					gitFixture(t, f.tree, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture")
					gitFixture(t, f.tree, "update-index", "--force-remove", "--", ".LoCaL/manifest")
				}
			}
			if got, err := Artifacts(t.Context(), f.home, tree); err != nil || len(got) != 0 {
				t.Fatalf("wrong-case path admitted: %v %v", got, err)
			}
			if RecheckArtifact(t.Context(), f.home, tree, list[0]) == nil {
				t.Fatal("old preview accepted")
			}
		})
	}
}
