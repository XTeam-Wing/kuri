package tempfiles

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestSeparateManualReview(t *testing.T) {
	r := fixture(t)
	for _, name := range []string{
		"custom QA/preview.html", "custom QA/results/screenshot.png", "custom QA/scripts/check.js",
		"custom QA/run.log", "custom QA/node_modules/lib/package.json", "custom QA/node_modules/.package-lock.json",
		"custom QA/node_modules/.bin/tool.js", "scripts/main.go", "app/test.c", "other/unknown.dat",
		"record/output.log", "library/node_modules/lib/index.js", "build-101/sample.o",
	} {
		put(t, r, name)
	}
	age(t, put(t, r, "old.log"), 96)
	all := readFixture(t, r)
	for _, name := range []string{"custom QA", "scripts", "app", "other", "record", "library", "build-101"} {
		e := all[name]
		if !e.Manual || e.Eligible || e.Purpose == "" || e.Caution == "" {
			t.Fatalf("%s should require individual confirmation: %+v", name, e)
		}
		must(t, CheckManual(t.Context(), r, e))
		if Check(t.Context(), r, e) == nil {
			t.Fatal("manual record authorized batch")
		}
	}
	e := all["custom QA"]
	if e.Purpose != "界面验收与运行记录" || strings.Contains(e.Caution+e.Purpose, "custom QA") {
		t.Fatal("purpose is not an anonymous category")
	}
	for _, word := range []string{"源码或脚本", "日志", "图片", "网页", "依赖包"} {
		if !strings.Contains(e.Caution, word) {
			t.Errorf("missing evidence %s", word)
		}
	}
	forged := e
	forged.Manual, forged.Eligible = false, true
	if Check(t.Context(), r, forged) == nil || CheckManual(t.Context(), r, all["old.log"]) == nil {
		t.Fatal("cross-protocol authorization")
	}
	put(t, r, "custom QA/credentials.json")
	if CheckManual(t.Context(), r, e) == nil {
		t.Fatal("new protected descendant not detected")
	}
}

func TestTempHiddenEmpty(t *testing.T) {
	r := fixture(t)
	for _, name := range []string{"ordinary-folder", ".tmpAbc12D", ".tmpabc123", ".tmpABC987", ".tmpabcdef", ".tmpABCDE9a", ".tmp.Fu1Df7", ".hidden", ".tmpA9bZ7v"} {
		path := filepath.Join(r[0].Path, name)
		must(t, os.Mkdir(path, 0700))
		if name != ".tmpA9bZ7v" {
			age(t, path, 150)
		}
	}
	age(t, put(t, r, ".tmpAaBb09/example.o"), 150)
	age(t, filepath.Join(r[0].Path, ".tmpAaBb09"), 150)
	all := readFixture(t, r)
	for name, e := range all {
		if e.Empty != (name != ".tmpAaBb09") || e.Eligible != (name == ".tmpAbc12D") || e.Manual != (name == "ordinary-folder") {
			t.Fatalf("wrong distinction between empty and eligible: %+v", e)
		}
	}
	must(t, Check(t.Context(), r, all[".tmpAbc12D"]))
	must(t, CheckManual(t.Context(), r, all["ordinary-folder"]))
}

func TestManualVeto(t *testing.T) {
	r := fixture(t)
	for _, path := range []string{
		"project/.git/HEAD", "linked/.git", "nested/child/.svn/example", "keys/id_ed25519",
		"credentials/api-key.json", "private/runtime.log", "test/.env.local", "cache/session.txt",
		"database/local.db", "data/backup.tar.gz", "data-dir/old.sql", "other/.hidden",
		"config/settings.ini", "output/logs/secret.log", "system/com.apple.keep",
		"bare/HEAD", "bare/objects/obj", "bare/refs/main", "cloud/inaccessible.js",
	} {
		put(t, r, path)
	}
	must(t, os.Chmod(filepath.Join(r[0].Path, "cloud/inaccessible.js"), 0))
	must(t, os.Mkdir(filepath.Join(r[0].Path, "special"), 0700))
	must(t, syscall.Mkfifo(filepath.Join(r[0].Path, "special/pipe"), 0600))
	all := readFixture(t, r)
	for _, e := range all {
		if e.Manual || e.Eligible || e.Empty || e.Caution == "" {
			t.Fatalf("protected item became movable: %+v", e)
		}
		e.Manual = true
		if CheckManual(t.Context(), r, e) == nil {
			t.Fatal("forged manual record accepted")
		}
	}
	if !strings.Contains(all["project"].Purpose, "Git") || !strings.Contains(all["bare"].Purpose, "Git") {
		t.Fatal("repository evidence lost")
	}
}

func TestManualLinks(t *testing.T) {
	r := fixture(t)
	outside := fixture(t)
	target := put(t, outside, "hidden/.git/HEAD")
	dir := filepath.Join(r[0].Path, "ordinary-folder")
	must(t, os.Mkdir(dir, 0700))
	must(t, os.Symlink(filepath.Dir(filepath.Dir(target)), filepath.Join(dir, "linked")))
	must(t, os.Link(target, filepath.Join(dir, "data.png")))
	must(t, os.Symlink(dir, filepath.Join(r[0].Path, "rootlink")))
	all := readFixture(t, r)
	e := all["ordinary-folder"]
	if len(all) != 1 || !e.Manual || e.Eligible || e.Private != 0 || e.Files != 1 || !strings.Contains(e.Caution, "硬链接") {
		t.Fatalf("bad link handling: %+v", all)
	}
	must(t, CheckManual(t.Context(), r, e))
	must(t, os.Rename(filepath.Join(dir, "linked"), filepath.Join(dir, "renamed")))
	if CheckManual(t.Context(), r, e) == nil {
		t.Fatal("stale link identity accepted")
	}
}
