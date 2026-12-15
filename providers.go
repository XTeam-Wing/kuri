package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Credentials never live in a configuration, preset or cache identifier.
type providerConfig struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	BaseURL  string `json:"baseURL"`
	Protocol string `json:"protocol"`
}

type providerPreset struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	BaseURL  string `json:"baseURL"`
	Protocol string `json:"protocol"`
	Model    string `json:"model"`
	Region   string `json:"region"`
}

func providerPresets() []providerPreset {
	return []providerPreset{
		{"minimax", "MiniMax 国内站", "https://api.minimax.cn/v1", "responses", "", "国内"},
		{"ark", "火山方舟", "https://ark.cn-beijing.volces.com/api/v3", "chat", "", "国内"},
		{"deepseek", "DeepSeek", "https://api.deepseek.com", "chat", "", "国内"},
		{"dashscope", "阿里云百炼", "https://dashscope.aliyuncs.com/compatible-mode/v1", "chat", "", "国内"},
		{"openai", "OpenAI", "https://api.openai.com/v1", "responses", "", "海外"},
		{"codex", "OpenAI Codex", "https://api.openai.com/v1", "responses", "", "海外"},
		{"anthropic", "Anthropic Claude", "https://api.anthropic.com/v1", "anthropic", "", "海外"},
		{"minimax-intl", "MiniMax 国际站", "https://api.minimax.io/v1", "responses", "", "海外"},
		{"custom", "自定义 API", "", "chat", "", "自定义"},
	}
}

var protocolPaths = map[string]string{
	"responses": "/responses",
	"chat":      "/chat/completions",
	"anthropic": "/messages",
}

func validModelID(id string) bool {
	return id != "" && len(id) <= 256 && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) })
}

func normalizeProvider(c providerConfig) (providerConfig, error) {
	c, err := normalizeRoute(c)
	if err != nil {
		return providerConfig{}, err
	}
	if !validModelID(c.Model) {
		return providerConfig{}, errors.New("请填写有效的模型 ID 或接入点 ID")
	}
	return c, nil
}

// The models endpoint needs a destination, but no model has been selected yet.
func normalizeRoute(c providerConfig) (providerConfig, error) {
	c.Provider = strings.TrimSpace(c.Provider)
	c.Model = strings.TrimSpace(c.Model)
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.Protocol = strings.TrimSpace(c.Protocol)
	if c.Provider == "" {
		return providerConfig{}, errors.New("请先选择 API 服务")
	}
	for _, p := range providerPresets() {
		if p.ID != c.Provider {
			continue
		}
		if c.Protocol == "" {
			c.Protocol = p.Protocol
		}
		if c.Provider == "custom" {
			base, err := customBase(c.BaseURL, c.Protocol)
			if err != nil {
				return providerConfig{}, err
			}
			c.BaseURL = base
		} else {
			if c.Protocol != p.Protocol || (c.BaseURL != "" && c.BaseURL != p.BaseURL) {
				return providerConfig{}, errors.New("预设的地址和协议固定，使用其他地址请切换到自定义 API")
			}
			c.BaseURL = p.BaseURL
		}
		return c, nil
	}
	return providerConfig{}, errors.New("请选择支持的 API 服务")
}

func customBase(raw, protocol string) (string, error) {
	if protocolPaths[protocol] == "" {
		return "", errors.New("请选择支持的 API 协议")
	}
	invalid := errors.New("请输入有效的 HTTPS 地址，不要包含凭证、查询参数或片段")
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(raw, "?#\\") || strings.HasSuffix(u.Host, ":") ||
		strings.ContainsAny(u.Path, "?#\\") || strings.ContainsFunc(u.Path, unicode.IsControl) ||
		strings.ContainsFunc(raw, unicode.IsSpace) || (u.Path != "" && path.Clean(u.Path) != u.Path) {
		return "", invalid
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", invalid
		}
	}
	// Never trust a hostname resolving to loopback for cleartext transport.
	local := u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if u.Scheme != "https" && !(local && u.Scheme == "http") {
		return "", invalid
	}
	u.Host = strings.ToLower(u.Host)
	if u.Path == "" {
		u.Path = "/v1"
	}
	for other, suffix := range protocolPaths {
		if strings.HasSuffix(u.Path, suffix) && other != protocol {
			return "", errors.New("接口路径与协议不匹配，请检查所选协议")
		}
	}
	return u.String(), nil
}

// Custom endpoints accept a base URL including its version prefix, or the
// exact URL of the requested method. Never try another path on failure.
func (c providerConfig) endpoint() string {
	suffix := protocolPaths[c.Protocol]
	if strings.HasSuffix(c.BaseURL, suffix) {
		return c.BaseURL
	}
	return c.BaseURL + suffix
}

func (c providerConfig) cacheID() string {
	normalized, err := normalizeProvider(c)
	if err != nil {
		return ""
	}
	normalized.BaseURL = normalized.endpoint()
	data, _ := json.Marshal(normalized)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func noCloudRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func cloudClient() *http.Client {
	return &http.Client{Timeout: 70 * time.Second, CheckRedirect: noCloudRedirect}
}

func (c providerConfig) authenticate(req *http.Request, key string) {
	if c.Protocol == "anthropic" {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}
}

// Keep the transport but never share cookies or send either key header
// to a redirect target, even with a caller-supplied HTTP client.
func boundedCloudClient(client *http.Client) *http.Client {
	bounded := cloudClient()
	if client != nil {
		bounded.Transport = client.Transport
		if client.Timeout > 0 && client.Timeout < bounded.Timeout {
			bounded.Timeout = client.Timeout
		}
	}
	return bounded
}

func (c providerConfig) payload(prompt string, limit int) []byte {
	body := map[string]any{"model": c.Model, "stream": false}
	if c.Protocol == "responses" {
		body["input"], body["max_output_tokens"], body["store"] = prompt, limit, false
		if c.Provider == "minimax" || c.Provider == "minimax-intl" {
			body["reasoning"] = map[string]string{"effort": "low"}
		}
	} else {
		body["messages"] = []map[string]string{{"role": "user", "content": prompt}}
		body["max_tokens"] = limit
		if c.Provider == "deepseek" {
			body["thinking"] = map[string]string{"type": "disabled"}
		}
	}
	data, _ := json.Marshal(body)
	return data
}

func (c providerConfig) complete(ctx context.Context, key string, client *http.Client, prompt string, limit int) (string, error) {
	c, err := normalizeProvider(c)
	if err != nil {
		return "", err
	}
	if !validKey(key) || strings.Contains(c.Model, key) || strings.Contains(c.BaseURL, key) {
		return "", errors.New("请输入有效的 API Key")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(), bytes.NewReader(c.payload(prompt, limit)))
	if err != nil {
		return "", errors.New("无法准备 API 请求")
	}
	req.Header.Set("Content-Type", "application/json")
	c.authenticate(req, key)
	bounded := boundedCloudClient(client)
	resp, err := bounded.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("无法连接 API，请检查地址和网络")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case 401, 402, 403, 429:
		return "", errCloudDenied
	case 400, 404, 405, 422:
		return "", fmt.Errorf("%w。请检查协议、模型 ID 或推理接入点和接口地址", errCloudDenied)
	default:
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			return "", fmt.Errorf("%w。已阻止重定向，请直接填写最终地址", errCloudDenied)
		}
		return "", errors.New("API 暂时不可用，请稍后重试")
	}
	const maxBody = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err == nil && len(data) <= maxBody {
		if text := completionText(c.Protocol, data); text != "" && !strings.Contains(text, key) {
			return text, nil
		}
	}
	return "", errors.New("未收到完整的模型文本，请检查所用协议与模型")
}

type providerPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Extract only final assistant text. Ignore chain-of-thought, tool output
// and diagnostic fields even if the service wraps an error in HTTP 200.
func completionText(protocol string, data []byte) string {
	var body struct {
		Error  json.RawMessage
		Status string
		Text   string `json:"output_text"`
		Output []struct {
			Type    string
			Content []providerPart
		}
		Content []providerPart
		Stop    string `json:"stop_reason"`
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Message struct{ Content json.RawMessage }
		}
	}
	if json.Unmarshal(data, &body) != nil || (len(body.Error) > 0 && string(body.Error) != "null") {
		return ""
	}
	var result strings.Builder
	appendText := func(parts []providerPart, kind string) {
		for _, p := range parts {
			if p.Type == kind {
				result.WriteString(p.Text)
			}
		}
	}
	switch protocol {
	case "responses":
		if body.Status != "" && body.Status != "completed" {
			return ""
		}
		if text := strings.TrimSpace(body.Text); text != "" {
			return text
		}
		for _, msg := range body.Output {
			if msg.Type == "message" {
				appendText(msg.Content, "output_text")
			}
		}
	case "anthropic":
		if body.Stop != "" && body.Stop != "end_turn" && body.Stop != "stop_sequence" {
			return ""
		}
		appendText(body.Content, "text")
	case "chat":
		if len(body.Choices) == 0 {
			return ""
		}
		first := body.Choices[0]
		if first.Finish != "" && first.Finish != "stop" {
			return ""
		}
		var text string
		if json.Unmarshal(first.Message.Content, &text) == nil {
			return strings.TrimSpace(text)
		}
		var parts []providerPart
		if json.Unmarshal(first.Message.Content, &parts) == nil {
			appendText(parts, "text")
		}
	}
	return strings.TrimSpace(result.String())
}
