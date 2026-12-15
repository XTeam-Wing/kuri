package gui

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kuri/internal/advice"
	"kuri/internal/assessment"
	"kuri/internal/provider"
)

func TestPaidSummariesStayAnonymous(t *testing.T) {
	const key = "key-not-visible-in-storage"
	home := t.TempDir()
	instance := newApp(t.Context(), home, home)
	var calls atomic.Int32
	for _, id := range []string{"private-id", "private-id-copy"} {
		instance.items[id] = advice.Item{ID: id, Path: home + "/private-path", Name: "Go 构建缓存", Group: "cache", Size: 11e9, Private: 2e9, Branch: "private-branch", Purpose: "private-purpose", AI: "本机说明。", Method: "generated", Provider: "deepseek", Profile: "blocked", Active: "private-active", Risk: "keep"}
	}
	client := &http.Client{Transport: reviewTransport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		data, err := io.ReadAll(req.Body)
		if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), key) || strings.Contains(string(data), home) {
			t.Error("private value reached model")
		}
		var payload struct{ Input string }
		var groups []map[string]string
		if json.Unmarshal(data, &payload) != nil || !strings.HasPrefix(payload.Input, assessment.SummaryPrompt) || json.Unmarshal([]byte(strings.TrimPrefix(payload.Input, assessment.SummaryPrompt)), &groups) != nil || len(groups) != 1 || len(groups[0]) != 3 || groups[0]["占用"] != "至少10GB" || groups[0]["独占"] != "1至10GB" || groups[0]["用途"] == "" {
			t.Error("unexpected group or unknown field")
			return reviewResponse(500, ""), nil
		}
		out, _ := json.Marshal([]map[string]string{{"用途": groups[0]["用途"], "摘要": "缓存用于复用编译产物，移走后会增加编译时间。"}})
		response, _ := json.Marshal(map[string]string{"output_text": string(out)})
		return reviewResponse(200, string(response)), nil
	})}
	for range 2 {
		if err := instance.startCloud(provider.Config{Provider: "minimax", Model: "MiniMax-M4"}, key, client); err != nil {
			t.Fatal(err)
		}
		instance.reviewLock.Lock()
		instance.reviewLock.Unlock()
	}
	state := instance.state()
	if calls.Load() != 1 || len(state.Items) != 2 || state.Analyzing || state.CloudError != "" {
		t.Fatal("expected a single deduplicated request")
	}
	for _, row := range state.Items {
		if row.Provider != "minimax" || row.Profile != "blocked" || row.Risk != "keep" || row.Active != "private-active" || !strings.HasPrefix(row.AI, "缓存用于") {
			t.Fatal("bad annotation or changed protections")
		}
	}
	cache, err := os.ReadFile(filepath.Join(home, "last.json"))
	if err != nil || strings.Contains(string(cache), key) {
		t.Fatal("cache missing or contains key")
	}
}

func TestUnsafeBatchTextRejected(t *testing.T) {
	if got := assessment.WithoutEstimates("这是项目依赖，共享空间有限，重装需要联网。"); got != "这是项目依赖，重装需要联网。" {
		t.Fatal("retained unverified storage estimate")
	}
	if got := assessment.WithoutEstimates("保存共享依赖，包含工具，移走后可能无法启动。"); got != "保存共享依赖，包含工具，移走后可能无法启动。" {
		t.Fatal("changed a factual statement")
	}
	if got := assessment.WithoutEstimates("保存软件依赖；移走后需要重装，且共享空间有限。"); got != "保存软件依赖，移走后需要重装。" {
		t.Fatal("unverified comparison at end")
	}
	for _, text := range []string{"可删除此目录。", "建议立即清理。", "文件已经备份了 /tmp。", "请输入密码。", "预计释放 20GB。", "没有风险。", "清理会影响开发。\n无需备份。"} {
		if assessment.ValidText(text) {
			t.Errorf("unsafe: %s", text)
		}
	}
	req := assessment.Signal{Purpose: "项目工作副本", Allocated: "不足10MB", Exclusive: "未确定"}
	client := &http.Client{Transport: reviewTransport(func(*http.Request) (*http.Response, error) {
		return reviewResponse(200, `{"output_text":"[{\"用途\":\"其他\",\"摘要\":\"这项缓存会再生成。\"}]"}`), nil
	})}
	rows, err := assessment.Summarize(t.Context(), provider.Config{Provider: "minimax", Model: "MiniMax-M4"}, "fake-key", client, []assessment.Signal{req})
	if err != nil || len(rows) != 1 || rows[0] != "" {
		t.Fatal("mismatched category accepted")
	}
}

func TestSummaryCacheBoundaries(t *testing.T) {
	item := advice.Item{Name: "Go 构建缓存", Group: "cache", Size: 3e9, Private: 2e9, AI: "缓存用于复用编译产物，移走后会增加编译时间。", Method: "generated", Provider: "minimax"}
	changed := item
	changed.Size += 2048
	if !assessment.Matches(item, changed) {
		t.Error("same signal should not require payment")
	}
	changed.Private = 2e6
	if assessment.Matches(item, changed) {
		t.Error("reused different space signal")
	}
	changed = item
	changed.Name = "诊断日志"
	if assessment.Matches(item, changed) {
		t.Error("reused different purpose")
	}
	changed = item
	changed.Group = "docker"
	if assessment.Anonymize(changed).Exclusive != "未确定" {
		t.Error("guest bytes presented as host savings")
	}
}

func TestBatchFailureFallsBack(t *testing.T) {
	home := t.TempDir()
	instance := newApp(t.Context(), home, home)
	instance.items["item"] = advice.Item{ID: "item", Size: 10, Private: 9, Purpose: "本机", AI: "本机数据说明。", Provider: "deepseek"}
	client := &http.Client{Timeout: time.Second, Transport: reviewTransport(func(*http.Request) (*http.Response, error) {
		return reviewResponse(429, "untrusted private message"), nil
	})}
	if err := instance.startCloud(provider.Config{Provider: "minimax", Model: "MiniMax-M4"}, "fake-key", client); err != nil {
		t.Fatal(err)
	}
	instance.reviewLock.Lock()
	instance.reviewLock.Unlock()
	current := instance.state()
	if current.CloudError == "" || strings.Contains(current.CloudError, "private") || current.Items[0].Provider != "deepseek" || current.Analyzing {
		t.Fatal("no fallback")
	}
}

func TestBatchTimeoutDoesNotBlockOthers(t *testing.T) {
	home := t.TempDir()
	a := newApp(t.Context(), home, home)
	names := []string{"Go 构建缓存", "Go 静态检查缓存", "Go 导入索引", "Trivy 数据库缓存", "模型", "应用更新包", "软件包索引", "浏览器扩展安装包", "图形缓存", "诊断日志", "代码缓存", "项目缓存", "预编译包缓存"}
	for _, name := range names {
		a.items[name] = advice.Item{ID: name, Group: "cache", Name: name, Purpose: "本机", Size: 10, Private: 9, AI: "本机数据说明。", Provider: "deepseek"}
	}
	var calls, active, peak atomic.Int32
	both := make(chan struct{})
	client := &http.Client{Transport: reviewTransport(func(r *http.Request) (*http.Response, error) {
		n := active.Add(1)
		defer active.Add(-1)
		if n > peak.Load() {
			peak.Store(n)
		}
		call := calls.Add(1)
		if call == 1 {
			select {
			case <-both:
			case <-time.After(time.Second):
				t.Error("second batch did not start")
			}
			return nil, os.ErrDeadlineExceeded
		}
		if call == 2 {
			close(both)
		}
		var payload struct{ Input string }
		var items []assessment.Signal
		if json.NewDecoder(r.Body).Decode(&payload) != nil || json.Unmarshal([]byte(strings.TrimPrefix(payload.Input, assessment.SummaryPrompt)), &items) != nil || len(items) > 6 {
			t.Error("bad batch")
		}
		var out []map[string]string
		for _, item := range items {
			out = append(out, map[string]string{"用途": item.Purpose, "摘要": "这类数据供应用使用，移动可能影响运行。"})
		}
		text, _ := json.Marshal(out)
		b, _ := json.Marshal(map[string]string{"output_text": string(text)})
		return reviewResponse(200, string(b)), nil
	})}
	if err := a.startCloud(provider.Config{Provider: "minimax", Model: "MiniMax-M4"}, "fixture-key", client); err != nil {
		t.Fatal(err)
	}
	a.reviewLock.Lock()
	a.reviewLock.Unlock()
	state := a.state()
	success := 0
	for _, i := range state.Items {
		if i.Provider == "minimax" {
			success++
		}
	}
	if calls.Load() != 3 || peak.Load() != 2 || success != 7 || state.CloudError == "" {
		t.Fatalf("calls %d peak %d success %d", calls.Load(), peak.Load(), success)
	}
}
