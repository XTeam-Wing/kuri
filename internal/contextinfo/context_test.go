package contextinfo

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func makeDir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

func db(t *testing.T, home, filename, sql string) {
	t.Helper()
	dir := makeDir(t, filepath.Join(home, ".codex"))
	cmd := exec.Command("/usr/bin/sqlite3", "-init", "/dev/null", filepath.Join(dir, filename), strings.ReplaceAll(sql, "$HOME", strings.ReplaceAll(home, "'", "''")))
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestBoundaryAndPriority(t *testing.T) {
	home := makeDir(t, t.TempDir())
	tree := makeDir(t, filepath.Join(home, "work"))
	for _, rel := range []string{"work/app", "work/nested/.git", "work-copy", "elsewhere"} {
		makeDir(t, filepath.Join(home, rel))
	}
	if err := os.Symlink(tree, filepath.Join(home, "alias")); err != nil {
		t.Fatal(err)
	}
	db(t, home, "state_9.sqlite", `CREATE TABLE threads(cwd,title); INSERT INTO threads VALUES('$HOME/work','release');`)
	db(t, home, "state_10.sqlite", `
	CREATE TABLE threads(cwd,name,title,updated_at,git_branch,is_pinned,archived,unrelated);
	INSERT INTO threads VALUES
	('$HOME/work','文档预览','secret','1700000000','topic',0,0,'hidden'),
	('$HOME/alias/app','组件列表','登录修复',1700000001000,'refs/heads/topic',1,0,'hidden'),
	('$HOME/work','发布','',1700000002,'topic',0,1,'hidden'),
	('$HOME/work','同目录其他任务','',1800000000,'unrelated',1,0,'hidden'),
	('$HOME/work/nested','排除','',1700000003,'topic',1,0,'hidden'),
	('$HOME/work-copy','排除','',1700000004,'topic',1,0,'hidden'),
	('$HOME/elsewhere','排除','',1700000005,'topic',1,0,'hidden');`)
	idx := Load(t.Context(), home)
	c := idx.Lookup(t.Context(), tree, "topic")
	if c.Threads != 3 || c.LastActive != 1700000002 || !c.Pinned || c.Purpose != "组件库列表页" || c.Source != "Codex 任务名归纳" {
		t.Fatalf("wrong association %+v", c)
	}
	if got := idx.Lookup(t.Context(), filepath.Join(tree, "app"), "topic"); got.Threads != 1 || got.LastActive != 1700000001 {
		t.Fatalf("ancestor leakage %+v", got)
	}
	if got := idx.Lookup(t.Context(), tree, "different"); got.Threads != 0 || got.Pinned || got.LastActive != 0 {
		t.Fatalf("branch mismatch %+v", got)
	}
}

func TestMetadataAvailability(t *testing.T) {
	home := makeDir(t, t.TempDir())
	if !Load(t.Context(), home).MetadataOK() {
		t.Fatal("optional database absent")
	}
	db(t, home, "state_1.sqlite", "CREATE TABLE threads(cwd);")
	if !Load(t.Context(), home).MetadataOK() {
		t.Fatal("empty database should be readable")
	}
	db(t, home, "state_2.sqlite", "CREATE TABLE threads(unrelated);")
	if Load(t.Context(), home).MetadataOK() {
		t.Fatal("invalid database schema should not pass")
	}
}

func TestNoSensitiveTextLeavesIndex(t *testing.T) {
	home := makeDir(t, t.TempDir())
	tree := makeDir(t, filepath.Join(home, "repo"))
	db(t, home, "state_5.sqlite", `CREATE TABLE threads(cwd,title);INSERT INTO threads VALUES('$HOME/repo','虚构姓名 文档预览');`)
	c := Load(t.Context(), home).Lookup(t.Context(), tree, "feature/web")
	data, err := json.Marshal(c)
	if err != nil || strings.Contains(string(data), "虚构姓名") || c.Purpose != "文档预览" || c.Source != "Codex 标题归纳" || c.LastActive != 0 {
		t.Fatalf("unexpected derived fields %+v", c)
	}
	for _, raw := range []string{"请你修复登录", "login fix user@example.invalid", "https://example.invalid/test", "文档 token", "部署密码", "fix\n123456", strings.Repeat("test", 22), "buildings"} {
		if summary(raw) != "" {
			t.Fatal("unsafe or unrelated text produced a topic")
		}
	}
}

func runGit(t *testing.T, home, tree string, args ...string) {
	t.Helper()
	cmd := exec.Command("/usr/bin/git", args...)
	cmd.Dir = tree
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_ALLOW_PROTOCOL="}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestGitFallback(t *testing.T) {
	home := makeDir(t, t.TempDir())
	tree := makeDir(t, filepath.Join(home, "repo"))
	git := func(args ...string) { runGit(t, home, tree, args...) }
	git("init", "-q", "-b", "feature/docs-preview")
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-q", "--allow-empty", "-m", "fix: login for ExamplePerson")
	idx := Load(t.Context(), home)
	c := idx.Lookup(t.Context(), tree, "wrong")
	if len(c.Commit) != 10 || c.Threads != 0 || c.LastActive != 0 || c.Purpose != "文档预览" || c.Subject != "登录流程 · 问题修复" || c.Source != "Git 分支名推断" {
		t.Fatalf("unexpected branch and SHA %+v", c)
	}
	git("checkout", "--detach", "-q")
	c = idx.Lookup(t.Context(), tree, "feature/docs-preview")
	if c.Purpose != "用途待确认" || c.Subject == "" || c.LastActive != 0 {
		t.Fatalf("unexpected fallback %+v", c)
	}
}

func TestUnavailableAndCancelled(t *testing.T) {
	home := makeDir(t, t.TempDir())
	tree := makeDir(t, filepath.Join(home, "repo"))
	other := makeDir(t, t.TempDir())
	db(t, other, "state_1.sqlite", `CREATE TABLE threads(cwd,title);`)
	if err := os.Symlink(filepath.Join(other, ".codex"), filepath.Join(home, ".codex")); err != nil {
		t.Fatal(err)
	}
	if stateFile(home) != "" {
		t.Fatal("followed a redirected index")
	}
	if got := Load(t.Context(), home).Lookup(t.Context(), tree, "unclassified"); got.Purpose != "用途待确认" || got.LastActive != 0 {
		t.Fatal("invented a purpose")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := Load(ctx, home).Lookup(ctx, tree, "backend"); got.Purpose != "用途待确认" {
		t.Fatal("continued after cancellation")
	}
}
