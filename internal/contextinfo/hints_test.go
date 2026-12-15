package contextinfo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTechnicalLabels(t *testing.T) {
	for hint, want := range map[string]string{
		"release/v0.8.4":               "发布 v0.8.4",
		"server-v0.1.0":                "服务端发布 v0.1.0",
		"release/cli-v0.2.7":           "命令行发布 v0.2.7",
		"feature/web/phase-4":          "前端第 4 阶段",
		"backend-stage2":               "服务端第 2 阶段",
		"feature/component-unit-tests": "组件单元测试",
		"fix/api-timeout":              "服务接口超时处理 · 问题修复",
		"feature/ci-format":            "流水线代码规范检查",
		"docs-preview":                 "文档预览",
		"frontend-form-validation":     "前端表单校验",
		"backend-integration-test":     "服务端集成测试",
		"数据库迁移":                        "数据库 · 迁移",
		"前端单元测试":                       "前端页面 · 单元测试",
		"feature/unclassified":         "",
		"phase-9":                      "",
		"stage-review@person.example":  "",
		"token=private":                "",
		"release/v123456.4.2":          "",
	} {
		if got := describe(hint, true); got != want {
			t.Errorf("technical purpose for %s: got %q, want %q", hint, got, want)
		}
	}
}

func TestDirectorySlug(t *testing.T) {
	home := makeDir(t, t.TempDir())
	root := makeDir(t, filepath.Join(home, ".codex/worktrees/docs-preview/example"))
	idx := Load(t.Context(), home)
	c := idx.Lookup(t.Context(), root, "release/v0.8.4")
	if c.Purpose != "文档预览 · 发布 v0.8.4" || c.Source != "目录与分支名推断" {
		t.Fatalf("slug and branch %+v", c)
	}
	c = idx.Lookup(t.Context(), root, "")
	if c.Purpose != "文档预览" || c.Source != "工作树目录名推断" {
		t.Fatalf("slug only %+v", c)
	}
	c = idx.Lookup(t.Context(), root, "api-pagination")
	if c.Purpose != "服务接口分页" {
		t.Fatalf("stale slug overrode branch %+v", c)
	}
	main := makeDir(t, filepath.Join(home, "projects/examples/docs-preview"))
	if c := idx.Lookup(t.Context(), main, ""); c.Purpose != "用途待确认" {
		t.Fatal("repository name treated as purpose")
	}
}

func TestRelatedBranchesStayDistinct(t *testing.T) {
	for _, group := range [][]string{
		{"ui-theme", "frontend-responsive", "frontend-a11y", "web-chunk", "web-form-validation", "frontend-navigation"},
		{"backend-retry", "api-pagination", "backend-cache", "api-validation", "database-migration", "backend-logging"},
		{"web-unit-test", "web-integration-tests", "web-snapshot-tests", "web-e2e", "web-benchmark"},
		{"ci-lint", "ci-package", "ci-release", "container-image-build", "cli-release"},
	} {
		seen := map[string]bool{}
		for _, raw := range group {
			label := describe("feature/"+raw, true)
			if label == "" || seen[label] {
				t.Errorf("missing or duplicated label %q for %q", label, raw)
			}
			seen[label] = true
		}
	}
}

func TestSeparateDetachedTrees(t *testing.T) {
	home := makeDir(t, t.TempDir())
	source := makeDir(t, filepath.Join(home, "project"))
	git := func(args ...string) { runGit(t, home, source, args...) }
	git("init", "-q", "-b", "main")
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-q", "--allow-empty", "-m", "fix: login flow")
	first := filepath.Join(home, ".codex/worktrees/abcd/project")
	second := filepath.Join(home, ".codex/worktrees/efgh/project")
	git("worktree", "add", "-q", "--detach", first)
	git("worktree", "add", "-q", "--detach", second)
	for _, d := range []string{".local/integration-tests", "outputs/integration-reports"} {
		makeDir(t, filepath.Join(first, d))
	}
	db(t, home, "state_5.sqlite", `CREATE TABLE threads(cwd,name); INSERT INTO threads VALUES('$HOME/.codex/worktrees/abcd/project','导出');`)
	idx := Load(t.Context(), home)
	a, b := idx.Lookup(t.Context(), first, ""), idx.Lookup(t.Context(), second, "")
	if a.Commit == "" || a.Commit != b.Commit || a.Subject != b.Subject || a.Subject == "" {
		t.Fatal("expected the same source commit")
	}
	if a.Purpose != "集成测试" || a.Threads != 1 || b.Threads != 0 || b.Purpose != "用途待确认" {
		t.Fatalf("incorrect evidence %+v %+v", a, b)
	}
	if err := os.Symlink(filepath.Join(first, "outputs"), filepath.Join(second, "outputs")); err != nil {
		t.Fatal(err)
	}
	makeDir(t, filepath.Join(second, ".local/integration-tests"))
	if artifactPurpose(second) != "" {
		t.Fatal("reused outputs through a symlink")
	}
}

func TestArtifactEvidenceRequiresAgreement(t *testing.T) {
	for _, tc := range []struct {
		local, output, want string
	}{
		{"frontend-build", "web-dist", "前端构建"},
		{"backend-build", "server-artifacts", "服务端构建"},
		{"release-build", "release-packages", "版本发布"},
		{"unit-tests", "unit-coverage", "单元测试"},
		{"unit-tests", "integration-reports", ""},
		{"frontend", "web-dist", ""},
		{"build", "artifacts", ""},
		{"integration-tests", "integration-token-reports", ""},
	} {
		root := makeDir(t, t.TempDir())
		makeDir(t, filepath.Join(root, ".local", tc.local))
		makeDir(t, filepath.Join(root, "outputs", tc.output))
		if got := artifactPurpose(root); got != tc.want {
			t.Errorf("%s + %s: got %q, want %q", tc.local, tc.output, got, tc.want)
		}
	}
	root := makeDir(t, t.TempDir())
	for _, dir := range []string{".local/e2e-tests", "outputs/e2e-results", ".local/server-build", "outputs/server-dist"} {
		makeDir(t, filepath.Join(root, dir))
	}
	if artifactPurpose(root) != "" {
		t.Fatal("ambiguous evidence should not pick a task")
	}
}

func TestMergeCommitIsNotAPurpose(t *testing.T) {
	home := makeDir(t, t.TempDir())
	root := makeDir(t, filepath.Join(home, "repo"))
	runGit(t, home, root, "init", "-q", "-b", "unclassified")
	runGit(t, home, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-q", "--allow-empty", "-m", "Merge branch login-fix into main")
	if c := Load(t.Context(), home).Lookup(t.Context(), root, ""); c.Purpose != "用途待确认" || c.Subject == "" {
		t.Fatalf("merge attributed to directory %+v", c)
	}
}
