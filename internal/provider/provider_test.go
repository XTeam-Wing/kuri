package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type testTransport func(*http.Request) (*http.Response, error)

func (fn testTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		defer r.Body.Close()
	}
	return fn(r)
}

func testResponse(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}
}

func TestProviderPresetContracts(t *testing.T) {
	cases := map[string]struct{ base, protocol, model string }{
		"minimax":      {"https://api.minimax.cn/v1", "responses", "MiniMax-M4"},
		"minimax-intl": {"https://api.minimax.io/v1", "responses", "MiniMax-M4"},
		"ark":          {"https://ark.cn-beijing.volces.com/api/v3", "chat", "ep-test"},
		"deepseek":     {"https://api.deepseek.com", "chat", "deepseek-flash"},
		"dashscope":    {"https://dashscope.aliyuncs.com/compatible-mode/v1", "chat", "model-fixture"},
		"openai":       {"https://api.openai.com/v1", "responses", "gpt-5.4-mini"},
		"codex":        {"https://api.openai.com/v1", "responses", "codex-fixture"},
		"anthropic":    {"https://api.anthropic.com/v1", "anthropic", "claude-haiku-4-5"},
		"custom":       {"https://gateway.invalid/team/v1", "chat", "org/model-test"},
	}
	seen := map[string]bool{}
	for _, p := range Presets() {
		if seen[p.ID] || !Known(p.ID) || p.Name == "" || p.Region == "" || p.Model != "" {
			t.Fatalf("invalid preset %q", p.ID)
		}
		seen[p.ID] = true
	}
	if Known("") || Known("retired") || len(seen) != len(cases) {
		t.Fatal("unexpected provider catalog")
	}
	const key = "fixture-only-ephemeral"
	for id, want := range cases {
		t.Run(id, func(t *testing.T) {
			if !seen[id] {
				t.Fatal("missing preset")
			}
			c := Config{Provider: id}
			if id == "custom" {
				c.BaseURL = want.base + "/chat/completions/"
			}
			if _, err := Normalize(c); err == nil {
				t.Fatal("missing model ID silently selected a model")
			}
			c.Model = want.model
			calls := 0
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				url := want.base + map[string]string{"responses": "/responses", "anthropic": "/messages", "chat": "/chat/completions"}[want.protocol]
				if r.Method != "POST" || r.URL.String() != url || r.Header.Get("Content-Type") != "application/json" {
					t.Fatalf("wrong destination %s", r.URL)
				}
				if want.protocol == "anthropic" {
					if r.Header.Get("x-api-key") != key || r.Header.Get("anthropic-version") == "" || r.Header.Get("Authorization") != "" {
						t.Fatal("incorrect Messages headers")
					}
				} else if r.Header.Get("Authorization") != "Bearer "+key || r.Header.Get("x-api-key") != "" {
					t.Fatal("incorrect OpenAI-compatible headers")
				}
				b, err := io.ReadAll(r.Body)
				var body struct {
					Model, Input  string
					Messages      []struct{ Role, Content string }
					Max           int `json:"max_tokens"`
					Limit         int `json:"max_output_tokens"`
					Stream, Store *bool
				}
				if err != nil || strings.Contains(string(b), key) || json.Unmarshal(b, &body) != nil || body.Model != want.model || body.Stream == nil || *body.Stream {
					t.Fatal("invalid body")
				}
				if want.protocol == "responses" {
					if body.Input != "fixture" || body.Limit != 541 || body.Store == nil || *body.Store || body.Max != 0 || len(body.Messages) != 0 {
						t.Fatal("invalid responses envelope")
					}
					return testResponse(200, `{"status":"completed","output":[{"type":"reasoning","content":[{"type":"output_text","text":"omit"}]},{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`), nil
				}
				if body.Max != 541 || body.Input != "" || len(body.Messages) != 1 || body.Messages[0].Role != "user" || body.Messages[0].Content != "fixture" {
					t.Fatal("invalid messages envelope")
				}
				if want.protocol == "anthropic" {
					return testResponse(200, `{"content":[{"type":"thinking","thinking":"omit"},{"type":"text","text":"o"},{"type":"text","text":"k"}],"stop_reason":"end_turn"}`), nil
				}
				return testResponse(200, `{"choices":[{"message":{"content":" ok ","reasoning_content":"omit"},"finish_reason":"stop"}]}`), nil
			})}
			if text, err := c.Complete(t.Context(), key, client, "fixture", 541); err != nil || text != "ok" || calls != 1 {
				t.Fatalf("unexpected result %q %v calls=%d", text, err, calls)
			}
		})
	}
}

func TestProviderEndpointsAndIsolation(t *testing.T) {
	for _, tc := range []struct{ base, protocol, want string }{
		{"https://gateway.invalid", "chat", "https://gateway.invalid/v1/chat/completions"},
		{"https://gateway.invalid/v1/responses/", "responses", "https://gateway.invalid/v1/responses"},
		{"https://gateway.invalid/prefix/v1", "anthropic", "https://gateway.invalid/prefix/v1/messages"},
		{"http://127.0.0.1:7100/v1/messages", "anthropic", "http://127.0.0.1:7100/v1/messages"},
		{"http://[::1]:7100/", "", "http://[::1]:7100/v1/chat/completions"},
	} {
		c := Config{Provider: "custom", BaseURL: tc.base, Protocol: tc.protocol, Model: "fixture"}
		v, err := Normalize(c)
		if err != nil || v.endpoint() != tc.want {
			t.Errorf("%s: %q %v", tc.base, v.endpoint(), err)
		}
		digest := c.CacheID()
		if len(digest) != 64 || v.CacheID() != digest || strings.Contains(digest, "gateway.invalid") {
			t.Fatal("cache identity not stable or private")
		}
		v.BaseURL = tc.want
		if v.CacheID() != digest {
			t.Fatal("equivalent endpoints failed to share cache")
		}
		v.Model = "other"
		if v.CacheID() == digest {
			t.Fatal("mixed model caches")
		}
	}
	if (Config{}).CacheID() != "" {
		t.Fatal("no default API provider allowed")
	}
	if (Config{Provider: "minimax", Model: "example"}).CacheID() == (Config{Provider: "minimax-intl", Model: "example"}).CacheID() {
		t.Fatal("mixed regions")
	}
}

func TestProviderRejectsInvalidConfigBeforeNetwork(t *testing.T) {
	client := &http.Client{Transport: testTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid config triggered network")
		return nil, nil
	})}
	bad := []Config{
		{Provider: "not-real"}, {Provider: "ark"}, {Provider: "codex"},
		{Provider: "openai", Model: "example", Protocol: "chat"}, {Provider: "openai", Model: "example", BaseURL: "https://other.invalid/v1"},
		{Provider: "custom", BaseURL: "https://gateway.invalid"}, {Provider: "custom", BaseURL: "https://gateway.invalid", Model: "a", Protocol: "other"},
		{Provider: "openai", Model: "x\nfoo"}, {Provider: "openai", Model: strings.Repeat("x", 257)},
	}
	for _, raw := range []string{"", "relative", "ftp://example.invalid", "http://localhost", "http://127.0.0.1.invalid", "http://example.invalid/v1", "http://[::2]/", "https://user:pass@example.invalid", "https://example.invalid?key=fixture", "https://host/#a", "https://host?", "https://host#", "https://host:0", "https://host:70000", "https://host/%2e%2e", "https://host/v1/messages", "https://host/v1/responses", "https://host/v1%3Fx", "https://host/v1\\path"} {
		bad = append(bad, Config{Provider: "custom", Model: "fixture", BaseURL: raw, Protocol: "chat"})
	}
	for _, c := range bad {
		if _, err := c.Complete(t.Context(), "fake-key", client, "fixture", 100); err == nil || c.CacheID() != "" {
			t.Errorf("accepted %#v", c)
		}
	}
	if _, err := (Config{Provider: "minimax", Model: "example"}).Complete(t.Context(), "key", client, "fixture", 100); err == nil {
		t.Fatal("invalid key")
	}
	for _, c := range []Config{
		{Provider: "custom", BaseURL: "https://gateway.invalid/fake-key", Model: "fixture"},
		{Provider: "openai", Model: "fake-key"},
	} {
		if _, err := c.Complete(t.Context(), "fake-key", client, "fixture", 100); err == nil {
			t.Fatal("key must not be part of the address or model ID")
		}
	}
}

func TestProviderNoRedirectOrErrorEcho(t *testing.T) {
	const marker = "dummy-test-marker"
	for _, code := range []int{0, 200, 301, 302, 303, 307, 308, 400, 401, 402, 403, 404, 422, 429, 503} {
		calls := 0
		client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls > 1 {
				t.Fatal("replayed request")
			}
			if code == 0 {
				return nil, errors.New(marker)
			}
			out := testResponse(code, `{"content":[{"type":"text","text":"`+marker+`"}]}`)
			out.Header = http.Header{"Location": []string{"https://other.invalid"}}
			return out, nil
		})}
		got, err := (Config{Provider: "anthropic", Model: "example"}).Complete(t.Context(), marker, client, "fixture", 256)
		if got != "" || err == nil || strings.Contains(err.Error(), marker) || calls != 1 {
			t.Errorf("unexpected response for HTTP %d", code)
		}
		if code >= 300 && code < 500 && !errors.Is(err, ErrDenied) {
			t.Errorf("did not stop batch for HTTP %d", code)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	cancel()
	client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) { return nil, r.Context().Err() })}
	if _, err := (Config{Provider: "minimax", Model: "example"}).Complete(ctx, marker, client, "fixture", 256); !errors.Is(err, context.Canceled) {
		t.Fatal("lost cancellation")
	}
}

func TestProviderCustomLocalGateway(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /dev/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("missing gateway authentication")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"gateway test"}}]}`)
	})
	mux.HandleFunc("POST /redirect/messages", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/never", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/never", func(w http.ResponseWriter, r *http.Request) {
		t.Error("request followed redirect")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := Config{Provider: "custom", Model: "fixture", BaseURL: srv.URL + "/dev/v1"}
	got, err := c.Complete(t.Context(), "fixture-key", NewClient(), "fixture", 256)
	if got != "gateway test" || err != nil {
		t.Fatalf("unexpected gateway response %q, err %v", got, err)
	}
	c.Protocol, c.BaseURL = "anthropic", srv.URL+"/redirect"
	if _, err = c.Complete(t.Context(), "fixture-key", srv.Client(), "fixture", 256); !errors.Is(err, ErrDenied) {
		t.Fatal("redirect not blocked")
	}
}

func TestProviderIncompleteContent(t *testing.T) {
	for _, tc := range []struct{ protocol, body, want string }{
		{"chat", `{"choices":[{"message":{"content":[{"type":"text","text":"好"},{"type":"image_url","text":"忽略"}]}}]}`, "好"},
		{"responses", `{"output_text":" ok ","error":null}`, "ok"},
		{"responses", `{"output_text":"bad","error":{"message":"no"}}`, ""},
		{"responses", `{"output_text":"bad","status":"incomplete"}`, ""},
		{"responses", `{"output_text":"bad"}{}`, ""},
		{"chat", `{"choices":[{"finish_reason":"length","message":{"content":"bad"}}]}`, ""},
		{"anthropic", `{"stop_reason":"tool_use","content":[{"type":"text","text":"bad"}]}`, ""},
		{"chat", `{"choices":[{"message":{"reasoning_content":"omit"}}]}`, ""},
	} {
		if got := completionText(tc.protocol, []byte(tc.body)); got != tc.want {
			t.Errorf("%s: got %q", tc.protocol, got)
		}
	}
}

func TestValidKeyFormat(t *testing.T) {
	for _, tc := range []struct {
		key  string
		want bool
	}{
		{"", false}, {"1234567", false}, {"12345678", true}, {strings.Repeat("~", 4096), true},
		{strings.Repeat("~", 4097), false}, {"fixture key", false}, {"fixture\nkey", false}, {"fixture密钥", false},
	} {
		if ValidKey(tc.key) != tc.want {
			t.Errorf("invalid result for a fixture of length %d", len(tc.key))
		}
	}
}
