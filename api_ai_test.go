package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"kuri/internal/advice"
)

func serveAPI(t *testing.T, a *app, method, path string, body any, want int) []byte {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(method, "http://127.0.0.1:2020/api/"+path, strings.NewReader(string(data)))
	r.Header.Set("X-Kuri", a.token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.handler(r.Host).ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s: unexpected status %d, expected %d", path, w.Code, want)
	}
	return w.Body.Bytes()
}

func TestExplicitAPISettingsAndMigration(t *testing.T) {
	home := t.TempDir()
	a := newApp(t.Context(), home, home)
	if data := serveAPI(t, a, "GET", "providers", nil, 200); !strings.Contains(string(data), "codex") || !strings.Contains(string(data), "ark") {
		t.Fatal("missing providers")
	}
	const dummy = "api-only-fixture"
	cfg := providerConfig{Provider: "ark", Model: "ep-demo"}
	serveAPI(t, a, "POST", "provider/preferences", request{providerConfig: cfg, Key: dummy}, 400)
	serveAPI(t, a, "POST", "provider/preferences", cfg, 200)
	var saved providerConfig
	if json.Unmarshal(serveAPI(t, a, "GET", "provider/preferences", nil, 200), &saved) != nil || saved != cfg {
		t.Fatal("preference restoration")
	}
	st, err := os.Stat(filepath.Join(home, preferenceFile))
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("preference permissions")
	}
	for _, path := range []string{"provider/test", "review", "summarize"} {
		serveAPI(t, a, "POST", path, request{Key: dummy}, 400)
	}
	serveAPI(t, a, "POST", "provider/preferences", map[string]string{}, 200)
	if a.preferences() != (providerConfig{}) {
		t.Fatal("not reset")
	}
	a.last.Schema = snapshotSchema - 1
	a.last.Model = "retired"
	a.items["a"] = advice.Item{ID: "a", Provider: "retired", Method: "generated", AI: "无效的旧摘要。"}
	a.saveScan()
	b := newApp(t.Context(), home, home)
	if b.last.Model != "" || b.items["a"].AI != "" || b.items["a"].Provider != "" || b.last.Analyzing {
		t.Fatal("retired source survived")
	}
}

func TestExplicitAnalysisRoutes(t *testing.T) {
	const dummy = "api-only-fixture"
	const summary = "用于保存项目运行记录，移走后可能失去排查依据。"
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+dummy {
			t.Error("wrong endpoint or authorization")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error("cannot read fixture request")
		}
		for _, secret := range []string{dummy, "ui-demo", "shot.png", "private", "credential", "/Users/", "/var/", "branch", "fixture-title", "thread", "/tmp/"} {
			if strings.Contains(string(body), secret) {
				t.Error("raw metadata sent")
				break
			}
		}
		var payload struct{ Messages []struct{ Content string } }
		if json.Unmarshal(body, &payload) != nil || len(payload.Messages) != 1 {
			t.Error("invalid payload")
			return
		}
		prompt := payload.Messages[0].Content
		answer := summary
		if strings.HasPrefix(prompt, instruction) {
			var rows []signal
			if json.Unmarshal([]byte(strings.TrimPrefix(prompt, instruction)), &rows) != nil || len(rows) == 0 {
				t.Error("bad batch")
				return
			}
			var out []map[string]string
			for _, row := range rows {
				out = append(out, map[string]string{"用途": row.Purpose, "摘要": summary})
			}
			b, _ := json.Marshal(out)
			answer = string(b)
		} else if !strings.Contains(prompt, "连接测试") {
			_, data, ok := strings.Cut(prompt, "\n")
			var metrics map[string]string
			if !ok || json.Unmarshal([]byte(data), &metrics) != nil || len(metrics) != 3 || metrics["用途"] == "" || metrics["占用"] == "" || metrics["独占"] == "" {
				t.Error("unexpected metadata")
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": answer}}}})
	}))
	defer srv.Close()
	cfg := providerConfig{Provider: "custom", BaseURL: srv.URL, Model: "demo", Protocol: "chat"}
	a, items := trashFixture(t)
	item := items[goCache]
	item.Purpose = "fixture-title"
	a.items = map[string]advice.Item{item.ID: item}
	q := request{providerConfig: cfg, Key: dummy, ID: item.ID}
	serveAPI(t, a, "POST", "provider/preferences", cfg, 200)
	serveAPI(t, a, "POST", "analyze", request{ID: item.ID}, 200)
	if calls.Load() != 0 {
		t.Fatal("implicit external request")
	}
	serveAPI(t, a, "POST", "provider/test", q, 200)
	for _, path := range []string{"analyze", "review"} {
		got := serveAPI(t, a, "POST", path, q, 200)
		if !strings.Contains(string(got), summary) {
			t.Fatalf("missing %s summary", path)
		}
	}
	for i := 0; i < 3; i++ {
		if i == 2 {
			q.Model = "different"
		}
		serveAPI(t, a, "POST", "summarize", q, 200)
		a.reviewLock.Lock()
		a.reviewLock.Unlock()
		if a.items[item.ID].AI != summary || a.items[item.ID].Provider != "custom" {
			t.Fatal("no batch summary")
		}
	}
	if calls.Load() != 5 {
		t.Fatalf("wrong number of requests: %d", calls.Load())
	}
	for _, name := range []string{preferenceFile, "last.json"} {
		b, e := os.ReadFile(filepath.Join(a.store, name))
		if e != nil || strings.Contains(string(b), dummy) || name == "last.json" && strings.Contains(string(b), srv.URL) {
			t.Error("credentials or endpoint in inventory")
		}
	}
	b, _ := testOrganize(t)
	_, temp := tempSelection(t, b, "ui-demo")
	temp.Key, temp.providerConfig = dummy, cfg
	for _, path := range []string{"organize/insight", "organize/analyze"} {
		got := serveAPI(t, b, "POST", path, temp, 200)
		if !strings.Contains(string(got), summary) {
			t.Fatalf("no %s summary", path)
		}
	}
	if len(a.history) > 0 || len(b.history) > 0 || calls.Load() != 7 {
		t.Fatal("unexpected action")
	}
}

func TestGroupSignalsDiscardFreeText(t *testing.T) {
	const secret = "private location"
	for _, area := range []string{"code", "temp"} {
		s := groupSummary{Area: area, Title: secret, Kind: secret, Root: secret, Reason: secret, Size: 1000000}
		if strings.Contains(groupSignal(s).Purpose, secret) {
			t.Fatal("unexpected metadata")
		}
	}
}
