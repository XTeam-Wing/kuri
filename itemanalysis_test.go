package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuri/internal/advice"
)

func analyzeFixture(t *testing.T, instance *app, item advice.Item) itemAnalysis {
	t.Helper()
	t.Setenv("HOME", instance.home)
	prev := instance.items[item.ID]
	raw, err := instance.analyzeItem(t.Context(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if instance.items[item.ID] != prev || len(instance.history) > 0 || instance.pending != nil || instance.busy {
		t.Fatal("read-only analysis modified cleanup state")
	}
	result := raw.(itemAnalysis)
	if result.Provider != "rules" || result.Method != "rules" || !strings.Contains(result.Warning, "规则") || result.AI == "" {
		t.Fatalf("missing offline fallback %+v", result)
	}
	data, err := json.Marshal(result)
	var fields map[string]any
	if err != nil || json.Unmarshal(data, &fields) != nil {
		t.Fatal("wire shape")
	}
	for _, key := range []string{"ai", "provider", "method", "purpose", "impact", "reason", "active", "warning", "parts", "files", "size", "private", "modified"} {
		if _, ok := fields[key]; !ok {
			t.Fatal(key)
		}
	}
	return result
}

func TestItemAnalysisLiveAndRestricted(t *testing.T) {
	instance, items := trashFixture(t)
	item := items[goCache]
	dir := filepath.Join(item.Path, "first")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte(strings.Repeat("t", 16384)), 0600); err != nil {
		t.Fatal(err)
	}
	view := analyzeFixture(t, instance, item)
	if view.Files != 2 || view.Size <= item.Size || len(view.Parts) != 1 || view.Parts[0].Name != "first" || view.Parts[0].Size <= 0 || !strings.Contains(view.Warning, "上次扫描不同") {
		t.Fatalf("live measurement missing %+v", view)
	}
	if _, err := instance.analyzeItem(t.Context(), "unknown"); !errors.Is(err, staleAnalysis) {
		t.Fatal("unknown item")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := instance.analyzeItem(ctx, item.ID); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation")
	}
	if err := os.Rename(item.Path, item.Path+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(item.Path+".moved", item.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := instance.analyzeItem(t.Context(), item.ID); !errors.Is(err, staleAnalysis) {
		t.Fatal("followed replaced path")
	}
}

func TestItemAnalysisModelAndRuntime(t *testing.T) {
	instance, _ := trashFixture(t)
	t.Setenv("HOME", instance.home)
	model := filepath.Join(instance.home, ".cache/modelscope/models")
	runtime := filepath.Join(instance.home, ".cache/codex-runtimes")
	for _, p := range []string{filepath.Join(model, "Qwen--Qwen2.5-0.5B-Instruct/snapshots/master/model.safetensors"), filepath.Join(runtime, "env/fixture")} {
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("placeholder"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := advice.Discover(t.Context(), instance.home, func(item advice.Item) {
		instance.mu.Lock()
		instance.items[item.ID] = item
		instance.mu.Unlock()
	}); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, item := range instance.items {
		switch item.Path {
		case model:
			got := analyzeFixture(t, instance, item)
			if !strings.Contains(got.Purpose, "Qwen") || !strings.Contains(got.Impact, "离线总结") || !strings.Contains(got.Impact, "失效") {
				t.Fatal("missing model dependency")
			}
			count++
		case runtime:
			got := analyzeFixture(t, instance, item)
			if !strings.Contains(got.Purpose, "Codex") || !strings.Contains(got.Impact, "重新安装") {
				t.Fatal("missing runtime dependency")
			}
			count++
		}
	}
	if count != 2 {
		t.Fatalf("fixtures discovered %d", count)
	}
}

func TestItemAnalysisProjectAndDocker(t *testing.T) {
	instance, item := worktreeFixture(t)
	if got := analyzeFixture(t, instance, item); !strings.Contains(got.Warning, "分支") || got.Files == 0 {
		t.Fatal("missing project explanation")
	}
	volume := dockerItem(filepath.Join(instance.home, ".docker"), "volume:sample", "未挂载卷 · sample", "review", "需要备份", 90000000)
	instance.items[volume.ID] = volume
	if got := analyzeFixture(t, instance, volume); got.Size != volume.Size || len(got.Parts) != 0 || !strings.Contains(got.Warning, "沿用") || !strings.Contains(got.Impact, "备份") {
		t.Fatalf("unavailable engine %+v", got)
	}
}

func TestAnalysisModelBoundary(t *testing.T) {
	const secret = "不可发送的内容"
	for _, group := range []string{"docker", "cache", "deps", "ai", "worktree"} {
		item := advice.Item{ID: secret, Name: secret, Path: "/" + secret, Group: group, Branch: secret, Purpose: secret, Reason: secret}
		item.Context.Purpose = secret
		item.Parts[0].Name = secret
		view := itemAnalysis{Purpose: secret, Impact: secret, Reason: secret, Active: secret, Warning: secret, Parts: []advice.Part{{Name: secret, Size: 77}}, Size: 90}
		req := analysisRequest(item, view, anonymousPurpose(item), time.Now())
		wire, err := json.Marshal(req)
		if err != nil || len(req.Choices) != 3 || strings.Contains(string(wire), secret) || strings.Contains(string(wire), "/") {
			t.Fatalf("raw item reached model for %s", group)
		}
	}
}

func TestItemAnalysisAPINeverAcceptsRawPath(t *testing.T) {
	instance, items := trashFixture(t)
	t.Setenv("HOME", instance.home)
	item := items[goCache]
	req := httptest.NewRequest("POST", "/api/analyze", strings.NewReader(`{"id":"`+item.ID+`","path":"/untrusted","key":"not-used"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Kuri", instance.token)
	response := httptest.NewRecorder()
	instance.api(response, req)
	var got itemAnalysis
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &got) != nil || got.Size != item.Size ||
		strings.Contains(response.Body.String(), "/untrusted") || got.Provider != "rules" {
		t.Fatalf("analysis returned %d: %s", response.Code, response.Body.String())
	}
}
