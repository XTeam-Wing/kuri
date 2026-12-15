package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type catalogTransport func(*http.Request) (*http.Response, error)

func (fn catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return fn(r)
}

const modelFixtureKey = "fixture-only-test-key"

func TestModelListProviders(t *testing.T) {
	for _, tc := range []struct{ id, address, base, protocol string }{
		{"minimax", "https://api.minimax.cn/v1/models", "", ""},
		{"minimax-intl", "https://api.minimax.io/v1/models", "", ""},
		{"openai", "https://api.openai.com/v1/models", "", ""},
		{"codex", "https://api.openai.com/v1/models", "", ""},
		{"ark", "https://ark.cn-beijing.volces.com/api/v3/models", "", ""},
		{"deepseek", "https://api.deepseek.com/models", "", ""},
		{"anthropic", "https://api.anthropic.com/v1/models", "", ""},
		{"custom", "https://example.invalid/dev/v3/models", "https://example.invalid/dev/v3/responses/", "responses"},
		{"custom", "https://example.invalid/api/models", "https://example.invalid/api/chat/completions", "chat"},
		{"custom", "https://example.invalid/ai/v1/models", "https://example.invalid/ai/v1/messages", "anthropic"},
		{"custom", "https://example.invalid/v1/models", "https://example.invalid", "chat"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			c := providerConfig{Provider: tc.id, BaseURL: tc.base, Protocol: tc.protocol}
			calls := 0
			client := &http.Client{Transport: catalogTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != "GET" || req.URL.String() != tc.address || req.ContentLength != 0 {
					t.Errorf("incorrect request: %s %s", req.Method, req.URL)
				}
				if tc.protocol == "anthropic" || tc.id == "anthropic" {
					if req.Header.Get("x-api-key") != modelFixtureKey || req.Header.Get("anthropic-version") == "" || req.Header.Get("authorization") != "" {
						t.Error("wrong Anthropic authentication")
					}
				} else if req.Header.Get("authorization") != "Bearer "+modelFixtureKey || req.Header.Get("x-api-key") != "" {
					t.Error("wrong authentication")
				}
				return reviewResponse(200, `{"data":[{"id":"org/model","name":"测试模型"},{"id":"org/model"},{"id":"b","display_name":"Beta","description":"private"}]}`), nil
			})}
			list, err := c.listModels(t.Context(), modelFixtureKey, client)
			if err != nil || calls != 1 || len(list.Models) != 2 || list.Models[0] != (modelEntry{"org/model", "测试模型"}) || list.Models[1].Name != "Beta" || list.Reference || list.Partial {
				t.Fatalf("catalog mismatch %+v, %v", list, err)
			}
			if (tc.id == "ark" || tc.id == "custom") && !list.Manual {
				t.Fatal("missing custom endpoint ID option")
			}
			data, _ := json.Marshal(list)
			if strings.Contains(string(data), "private") {
				t.Fatal("leaked extra field")
			}
		})
	}
}

func TestModelListPagination(t *testing.T) {
	for _, provider := range []string{"anthropic", "dashscope"} {
		t.Run(provider, func(t *testing.T) {
			c := providerConfig{Provider: provider}
			calls := 0
			client := &http.Client{Transport: catalogTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if calls > 2 {
					t.Fatal("extra pages")
				}
				if provider == "dashscope" {
					if req.URL.Host != "dashscope.aliyuncs.com" || req.URL.Path != "/api/v1/models" || req.URL.Query().Get("page_no") != fmt.Sprint(calls) {
						t.Fatalf("bad catalog path %s", req.URL)
					}
					return reviewResponse(200, fmt.Sprintf(`{"success":true,"output":{"total":2,"page_no":%d,"page_size":1,"models":[{"model":"model%d","name":"测试"}]}}`, calls, calls)), nil
				}
				if req.URL.Host != "api.anthropic.com" || req.URL.Path != "/v1/models" {
					t.Fatal("followed untrusted next URL")
				}
				if calls == 1 {
					return reviewResponse(200, `{"data":[{"id":"model1"}],"has_more":true,"last_id":"model1","next":"https://other.invalid/external"}`), nil
				}
				if req.URL.Query().Get("after_id") != "model1" {
					t.Fatal("cursor missing")
				}
				return reviewResponse(200, `{"data":[{"id":"model2"}],"has_more":false}`), nil
			})}
			list, err := c.listModels(t.Context(), modelFixtureKey, client)
			if err != nil || list.Partial || len(list.Models) != 2 || list.Models[1].ID != "model2" || calls != 2 {
				t.Fatalf("pagination: %+v %v", list, err)
			}
		})
	}
}

func TestModelListErrorsAndFallback(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   error
		manual bool
	}{
		{401, modelFixtureKey, errModelAuth, false},
		{403, "", nil, true}, {404, "", nil, true}, {405, "", nil, true}, {501, "", nil, true},
		{503, "", errModelCatalog, false},
		{200, `{"data":[],"base_resp":{"status_code":1004}}`, errModelAuth, false},
		{200, `{"data":[],"error":{"message":"private"}}`, errModelCatalog, false},
		{200, `{"output":{}}`, errModelCatalog, false},
		{200, `{"data":[{"id":"` + modelFixtureKey + `"}]}`, errModelCatalog, false},
		{200, `{"data":[]}` + strings.Repeat(" ", 2<<20), errModelCatalog, false},
	} {
		client := &http.Client{Transport: catalogTransport(func(r *http.Request) (*http.Response, error) { return reviewResponse(tc.status, tc.body), nil })}
		got, err := (providerConfig{Provider: "minimax"}).listModels(t.Context(), modelFixtureKey, client)
		if !errors.Is(err, tc.want) || got.Manual != tc.manual || got.Reference != tc.manual {
			t.Errorf("status %d %+v %v", tc.status, got, err)
		}
		if strings.Contains(fmt.Sprint(got, err), modelFixtureKey) || strings.Contains(fmt.Sprint(got, err), "private") {
			t.Fatal("exposed private content")
		}
	}
}

func TestModelListPartialAndPrivate(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: catalogTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		return reviewResponse(200, `{"data":[{"id":"safe","display_name":"`+modelFixtureKey+`"},{"id":"bad id"},{"id":"<bad>"}],"has_more":true,"last_id":"https://other.invalid"}`), nil
	})}
	got, err := (providerConfig{Provider: "anthropic"}).listModels(t.Context(), modelFixtureKey, client)
	if err != nil || calls != 1 || !got.Partial || !got.Manual || len(got.Models) != 1 || got.Models[0] != (modelEntry{ID: "safe"}) {
		t.Fatalf("partial results: %+v %v", got, err)
	}
}

func TestModelListLocalGateway(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"data":[]}`)
	})
	mux.HandleFunc("GET /redirect/models", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/never", 307) })
	mux.HandleFunc("/never", func(w http.ResponseWriter, r *http.Request) { t.Error("followed redirect") })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := providerConfig{Provider: "custom", BaseURL: srv.URL + "/v1/chat/completions"}
	list, err := c.listModels(t.Context(), modelFixtureKey, srv.Client())
	if err != nil || list.Models == nil || len(list.Models) != 0 || !list.Manual || list.Reference {
		t.Fatalf("empty list: %+v %v", list, err)
	}
	c.BaseURL = srv.URL + "/redirect"
	if _, err := c.listModels(t.Context(), modelFixtureKey, srv.Client()); err == nil {
		t.Fatal("redirect accepted")
	}
	c.BaseURL = srv.URL + "/unknown"
	list, err = c.listModels(t.Context(), modelFixtureKey, srv.Client())
	if err != nil || !list.Manual || list.Reference || len(list.Models) > 0 {
		t.Fatal("unsupported gateway must allow manual input without guessing models")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.listModels(ctx, modelFixtureKey, srv.Client()); !errors.Is(err, context.Canceled) {
		t.Errorf("lost cancellation %v", err)
	}
}
