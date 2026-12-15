package gui

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"kuri/internal/advice"
	"kuri/internal/assessment"
	"kuri/internal/provider"
)

type reviewTransport func(*http.Request) (*http.Response, error)

func (fn reviewTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	return fn(r)
}

func reviewResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}
}

func TestReviewPrivateFieldsStayLocal(t *testing.T) {
	const key = "fixture-only-not-a-real-key"
	home := t.TempDir()
	item := advice.Item{
		ID: "private-item-id", Branch: "private-branch", Name: "private-label",
		Path:   filepath.Join(home, "private-folder", "private-filename.txt"),
		Reason: "private-reason", Group: "cache", Icon: "npm", Risk: "low", Action: "trash",
		Size: 123456789, Private: 98765432, Modified: time.Now().Add(-85 * time.Hour).Unix(),
	}
	calls := 0
	client := &http.Client{Transport: reviewTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.String() != "https://api.minimax.cn/v1/responses" {
			t.Fatal("unexpected provider endpoint or method")
		}
		if r.Header.Get("Authorization") != "Bearer "+key || r.Header.Get("Content-Type") != "application/json" {
			t.Fatal("unexpected request headers")
		}
		for name := range r.Header {
			if name != "Authorization" && name != "Content-Type" {
				t.Fatal("unexpected extra header")
			}
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatal(err)
		}
		prompt, ok := payload["input"].(string)
		if !ok {
			t.Fatal("expected a single text prompt")
		}
		for _, forbidden := range []string{home, item.Path, "private-folder", filepath.Base(item.Path), item.ID, item.Branch, item.Name, item.Reason, key} {
			if strings.Contains(string(body), forbidden) || strings.Contains(prompt, forbidden) {
				t.Fatal("a local identifier or credential reached the request body")
			}
		}
		delete(payload, "input")
		want := map[string]any{
			"model": "MiniMax-M4", "max_output_tokens": float64(800), "stream": false, "store": false,
			"reasoning": map[string]any{"effort": "low"},
		}
		if !reflect.DeepEqual(payload, want) {
			t.Fatal("model or request envelope changed")
		}
		_, metrics, found := strings.Cut(prompt, "\n")
		var actual map[string]any
		if !found || json.Unmarshal([]byte(metrics), &actual) != nil {
			t.Fatal("missing anonymized metrics")
		}
		expected := map[string]any{
			"用途": assessment.Purpose(item), "占用": "100MB至1GB", "独占": "10至100MB",
		}
		if !reflect.DeepEqual(actual, expected) {
			t.Fatal("the anonymous metric allowlist or unit conversion changed")
		}
		return reviewResponse(http.StatusOK, `{"output_text":"  核实后再处理。 "}`), nil
	})}
	got, err := assessment.Review(t.Context(), assessment.Anonymize(item), provider.Config{Provider: "minimax", Model: "MiniMax-M4"}, key, client)
	if err != nil || calls != 1 || got != "核实后再处理。" {
		t.Fatalf("expected one successful review, got %d requests, err=%v", calls, err)
	}
}

func TestReviewResponseHandling(t *testing.T) {
	const marker = "private-fixture-token"
	tests := []struct {
		name, body, want string
		status           int
	}{
		{"nested text", `{"output":[{"type":"reasoning","content":[{"type":"output_text","text":"ignore"}]},{"type":"message","content":[{"type":"refusal","text":"ignore"},{"type":"output_text","text":"  重装可能耗时。  "}]}]}`, "重装可能耗时。", 200},
		{"blank", `{"output_text":"  "}`, "", 200},
		{"malformed", `{"output_text":"` + marker, "", 200},
		{"non-message", `{"output":[{"type":"reasoning","content":[{"type":"output_text","text":"` + marker + `"}]}]}`, "", 200},
		{"server error", `{"output_text":"` + marker + `"}`, "", 401},
		{"rate limited", marker, "", 429},
		{"transport error", "", "", 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := &http.Client{Transport: reviewTransport(func(*http.Request) (*http.Response, error) {
				if test.status == 0 {
					return nil, errors.New("private diagnostic " + marker)
				}
				return reviewResponse(test.status, test.body), nil
			})}
			text, err := assessment.Review(t.Context(), assessment.Anonymize(advice.Item{}), provider.Config{Provider: "minimax", Model: "MiniMax-M4"}, marker, client)
			if text != test.want || (err != nil) != (test.want == "") {
				t.Fatal("unexpected response or error state")
			}
			if err != nil && (strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), "private diagnostic")) {
				t.Fatal("provider or transport details leaked into the client error")
			}
		})
	}
}

func TestKuriAPIRequestGuards(t *testing.T) {
	const host = "127.0.0.1:23456"
	const origin = "http://" + host
	home := t.TempDir()
	instance := newApp(t.Context(), home, filepath.Join(home, "store"))
	instance.move = func(string) (string, error) {
		t.Fatal("no request should ever reach a filesystem operation")
		return "", nil
	}
	handler := instance.handler(host)
	for _, api := range []struct {
		method, path string
		validStatus  int
	}{
		{"GET", "/api/state", http.StatusOK},
		// No selection or confirmation. An authorized request only reaches input validation.
		{"POST", "/api/trash", http.StatusBadRequest},
		{"POST", "/api/summarize", http.StatusBadRequest},
	} {
		for _, test := range []struct {
			name, address, source, token string
			status                       int
		}{
			{"no token", host, origin, "", http.StatusNotFound},
			{"incorrect token", host, origin, "invalid", http.StatusNotFound},
			{"wrong host", "example.invalid", origin, instance.token, http.StatusNotFound},
			{"wrong origin", host, "https://example.invalid", instance.token, http.StatusNotFound},
			{"different port", host, "http://127.0.0.1:23457", instance.token, http.StatusNotFound},
			{"allowed", host, origin, instance.token, api.validStatus},
		} {
			t.Run(api.path+"/"+test.name, func(t *testing.T) {
				req := httptest.NewRequest(api.method, origin+api.path, strings.NewReader("{}"))
				req.Host = test.address
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Origin", test.source)
				if test.token != "" {
					req.Header.Set("X-Kuri", test.token)
				}
				out := httptest.NewRecorder()
				handler.ServeHTTP(out, req)
				if out.Code != test.status {
					t.Fatalf("got HTTP %d, want %d", out.Code, test.status)
				}
				if strings.Contains(out.Body.String(), instance.token) ||
					(out.Code == http.StatusNotFound && strings.Contains(out.Body.String(), home)) {
					t.Fatal("response exposed local data")
				}
			})
		}
	}
}
