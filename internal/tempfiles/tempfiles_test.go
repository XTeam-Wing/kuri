package tempfiles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func fixture(t testing.TB) []Root {
	t.Helper()
	p, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	return []Root{{Path: p, Label: "测试目录"}}
}

func put(t testing.TB, r []Root, rel string) string {
	t.Helper()
	p := filepath.Join(r[0].Path, rel)
	must(t, os.MkdirAll(filepath.Dir(p), 0700))
	must(t, os.WriteFile(p, []byte(strings.Repeat("sample", 1024)), 0600))
	return p
}

func age(t testing.TB, p string, hours int) {
	t.Helper()
	d := time.Now().Add(-time.Duration(hours) * time.Hour)
	must(t, os.Chtimes(p, d, d))
}

func readFixture(t *testing.T, r []Root) map[string]Entry {
	t.Helper()
	items, err := Scan(t.Context(), r)
	must(t, err)
	m := map[string]Entry{}
	for _, e := range items {
		if e.ID == "" || e.Reason == "" || e.Kind == "" || e.Inode == 0 || e.Size < e.Private || e.Private < 0 {
			t.Fatalf("bad entry %+v", e)
		}
		m[filepath.Base(e.Path)] = e
	}
	return m
}

func TestTemporaryFiles(t *testing.T) {
	r := fixture(t)
	for name, hours := range map[string]int{"today.log": 12, "yesterday.log": 48, "old.log": 96, "output.o": 25, "app.pyc": 25, "package.whl": 25, "sample.test": 25, "secret.log": 100, "unknown.bin": 96, ".hidden.log": 96, "com.apple.foo.log": 96, "普通日志.log": 96} {
		age(t, put(t, r, name), hours)
	}
	m := readFixture(t, r)
	if len(m) != 12 {
		t.Fatalf("got %d entries", len(m))
	}
	for _, expected := range []struct {
		name, kind string
		eligible   bool
	}{
		{"today.log", logs, false}, {"yesterday.log", logs, false}, {"old.log", logs, true},
		{"output.o", build, true}, {"app.pyc", cache, true}, {"package.whl", download, true},
		{"sample.test", test, true}, {"secret.log", protected, false}, {"unknown.bin", other, false},
		{".hidden.log", protected, false}, {"com.apple.foo.log", system, false}, {"普通日志.log", logs, true},
	} {
		e := m[expected.name]
		var st syscall.Stat_t
		must(t, syscall.Lstat(e.Path, &st))
		if e.Kind != expected.kind || e.Eligible != expected.eligible || e.Size != st.Blocks*512 || e.Modified != st.Mtimespec.Sec || e.Inode != st.Ino || e.Device != st.Dev || e.Private == 0 {
			t.Fatalf("unexpected file %+v want %+v", e, expected)
		}
		if (Check(t.Context(), r, e) == nil) != expected.eligible {
			t.Fatalf("check mismatch for %s", expected.name)
		}
	}
}

func TestDirectories(t *testing.T) {
	r := fixture(t)
	root := r[0].Path
	for _, name := range []string{"tmpabcdef12", "tmp.xQ91zta", "tmp-myproject", "tmp-mysource", "unclassified", "build-123", "com.apple.runtime"} {
		p := filepath.Join(root, name)
		must(t, os.Mkdir(p, 0700))
		age(t, p, 120)
	}
	for rel, hours := range map[string]int{"go-build88721/b001/_pkg_.a": 72, "test-abc/coverage.out": 36, "tmpabc999/test.log": 36,
		"build-999/main.o": 4, "tmpabc987/test.go": 96, "unknown/compiler.o": 96, "tmpabc321/photo.jpg": 120, "build-101/inner/config.ini": 120,
		"build-102/.git/locked": 120, "build-103/.gitignore": 120, "build-104/vendor/module.o": 120, "build-105/node_modules/module.o": 120} {
		p := put(t, r, rel)
		age(t, p, hours)
		for parent := filepath.Dir(p); parent != root; parent = filepath.Dir(parent) {
			age(t, parent, 120)
		}
	}
	m := readFixture(t, r)
	for _, name := range []string{"tmpabcdef12", "tmp.xQ91zta", "go-build88721", "test-abc"} {
		e := m[name]
		if !e.Eligible || !e.Dir {
			t.Fatalf("missing folder %+v", e)
		}
		must(t, Check(t.Context(), r, e))
		delete(m, name)
	}
	for _, name := range []string{"build-999", "tmpabc999", "build-104", "tmpabc987", "tmpabc321", "unknown", "unclassified"} {
		if _, ok := m[name]; !ok {
			t.Errorf("missing %s", name)
		}
	}
	for _, e := range m {
		if e.Eligible {
			t.Errorf("unsafe folder %+v", e)
		}
	}
	if e := m["build-999"]; e.Modified < time.Now().Add(-5*time.Hour).Unix() || e.Files != 1 {
		t.Fatalf("failed newest child check %+v", e)
	}
}

func TestSpecialAndChanged(t *testing.T) {
	r := fixture(t)
	root := r[0].Path
	file := put(t, r, "old.log")
	age(t, file, 100)
	must(t, os.Link(file, filepath.Join(root, "alias.log")))
	must(t, os.Symlink(file, filepath.Join(root, "symlink.log")))
	must(t, syscall.Mkfifo(filepath.Join(root, "fifo.log"), 0600))
	inside := put(t, r, "build-500/output.o")
	age(t, inside, 96)
	age(t, filepath.Dir(inside), 96)
	nested := put(t, r, "test-123/item.test")
	age(t, nested, 96)
	age(t, filepath.Dir(nested), 96)
	m := readFixture(t, r)
	if m["old.log"].Eligible || m["alias.log"].Eligible || m["symlink.log"].ID != "" || m["fifo.log"].ID != "" {
		t.Fatal("accepted link or fifo")
	}
	original := m["build-500"]
	must(t, Check(t.Context(), r, original))
	forged := original
	forged.Private++
	if Check(t.Context(), r, forged) == nil {
		t.Fatal("forged size accepted")
	}
	must(t, os.Rename(inside, filepath.Join(root, "saved")))
	newFile := put(t, r, "build-500/output.o")
	age(t, newFile, 96)
	age(t, filepath.Dir(newFile), 96)
	if Check(t.Context(), r, original) == nil {
		t.Fatal("new inode accepted")
	}
	must(t, os.Symlink(file, filepath.Join(filepath.Dir(nested), "copy")))
	age(t, filepath.Dir(nested), 96)
	if Check(t.Context(), r, m["test-123"]) == nil || readFixture(t, r)["test-123"].Eligible {
		t.Fatal("nested symlink accepted")
	}
}

func TestRootsAndCancel(t *testing.T) {
	r := fixture(t)
	alias := filepath.Join(r[0].Path, "alias")
	must(t, os.Symlink(r[0].Path, alias))
	if !ValidateRoot(r[0]) || ValidateRoot(Root{Path: alias}) || ValidateRoot(Root{Path: "relative"}) {
		t.Fatal("incorrect root validation")
	}
	for _, bad := range [][]Root{{{Path: alias}}, {{Path: "non-absolute"}}, {r[0], r[0]}} {
		if _, err := Scan(t.Context(), bad); err == nil {
			t.Fatal("unsafe root accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Scan(ctx, r); !errors.Is(err, context.Canceled) {
		t.Fatal("scan ignored cancellation")
	}
	if !errors.Is(Check(ctx, r, Entry{}), context.Canceled) {
		t.Fatal("check ignored cancellation")
	}
}

func TestUserTempParsing(t *testing.T) {
	const user = "/private/var/folders/ab/fixture123/T"
	t.Setenv("TMPDIR", "/untrusted")
	for _, arg := range []string{user, user + "/\n", strings.TrimPrefix(user, "/private") + "/\n"} {
		if parseUserTemp(arg) != user {
			t.Fatal("unexpected temp root parsing")
		}
	}
	for _, arg := range []string{"", "/untrusted", user + "/../C", user + "/nested", user + "\n/other", "/tmp", "relative"} {
		if parseUserTemp(arg) != "" {
			t.Fatal("unexpected temp directory accepted")
		}
	}
}

func TestNestedVeto(t *testing.T) {
	r := fixture(t)
	names := []string{"README.md", ".git/HEAD", "node_modules/ok.o", "server.go", "password.log", "data.db", "settings.json", "unknown.dat", "lib.c", "test.go.log", ".hidden.o", ".settings/data.o"}
	for i, bad := range names {
		dir := fmt.Sprintf("go-build%d", i+100)
		age(t, put(t, r, dir+"/safe.o"), 160)
		p := put(t, r, dir+"/"+bad)
		for p != r[0].Path {
			age(t, p, 160)
			p = filepath.Dir(p)
		}
	}
	m := readFixture(t, r)
	if len(m) != len(names) {
		t.Fatal("protected directories were dropped")
	}
	for _, e := range m {
		if e.Eligible || e.Kind != protected {
			t.Fatalf("unsafe descendant missed: %+v", e)
		}
	}
}

func TestTemporaryNameShape(t *testing.T) {
	for _, name := range []string{"tmp-myproject", "tmp-personal", "tmp-tools", "tmp.1234567", "tmp-abcdefgh", "tmp-x1", "tmp-project-files"} {
		if randomName(name) {
			t.Errorf("plain prefix accepted: %s", name)
		}
	}
	for _, name := range []string{"tmpab_cd123", "tmpabcdefgh", "tmp.1a2b3c", "tmp.fBUwzhaa"} {
		if !randomName(name) {
			t.Errorf("temporary name missed: %s", name)
		}
	}
}

func TestChangedAfterPreview(t *testing.T) {
	r := fixture(t)
	file := put(t, r, "one.log")
	age(t, file, 100)
	e := readFixture(t, r)["one.log"]
	must(t, Check(t.Context(), r, e))
	must(t, os.Rename(file, file+".old"))
	put(t, r, "one.log")
	age(t, file, 100)
	if Check(t.Context(), r, e) == nil {
		t.Fatal("replacement accepted")
	}
	fresh := readFixture(t, r)["one.log"]
	if Check(t.Context(), fixture(t), fresh) == nil {
		t.Fatal("different root accepted")
	}
	fresh.stamp = [32]byte{}
	if Check(t.Context(), r, fresh) == nil {
		t.Fatal("record without private identity accepted")
	}
}

func BenchmarkEmptyDirectories(b *testing.B) {
	r := fixture(b)
	for i := range 10000 {
		p := filepath.Join(r[0].Path, fmt.Sprintf("tmp%08d", i))
		must(b, os.Mkdir(p, 0700))
		age(b, p, 96)
	}
	b.ResetTimer()
	for range b.N {
		got, err := Scan(b.Context(), r)
		must(b, err)
		if len(got) != 10000 || !got[0].Eligible {
			b.Fatal("incomplete scan")
		}
	}
}
