// Package provider validates model routing and exchanges text with selected model APIs.
// It has no access to filesystem inventories, preferences or cleanup decisions.
package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Config contains routing choices only. Credentials are supplied per call.
type Config struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	BaseURL  string `json:"baseURL"`
	Protocol string `json:"protocol"`
}

// Preset describes one service offered in the settings UI.
type Preset struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	BaseURL  string `json:"baseURL"`
	Protocol string `json:"protocol"`
	Model    string `json:"model"`
	Region   string `json:"region"`
}

// Presets returns independent copies of all supported service definitions.
func Presets() []Preset {
	return []Preset{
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

// Known reports whether id is a supported preset, including custom routing.
func Known(id string) bool {
	for _, p := range Presets() {
		if p.ID == id {
			return true
		}
	}
	return false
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

// Normalize checks a model selection and resolves its canonical destination.
func Normalize(c Config) (Config, error) {
	c, err := normalizeRoute(c)
	if err != nil {
		return Config{}, err
	}
	if !validModelID(c.Model) {
		return Config{}, errors.New("请填写有效的模型 ID 或接入点 ID")
	}
	return c, nil
}

// The models endpoint needs a destination, but no model has been selected yet.
func normalizeRoute(c Config) (Config, error) {
	c.Provider = strings.TrimSpace(c.Provider)
	c.Model = strings.TrimSpace(c.Model)
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.Protocol = strings.TrimSpace(c.Protocol)
	if c.Provider == "" {
		return Config{}, errors.New("请先选择 API 服务")
	}
	for _, p := range Presets() {
		if p.ID != c.Provider {
			continue
		}
		if c.Protocol == "" {
			c.Protocol = p.Protocol
		}
		if c.Provider == "custom" {
			base, err := customBase(c.BaseURL, c.Protocol)
			if err != nil {
				return Config{}, err
			}
			c.BaseURL = base
		} else {
			if c.Protocol != p.Protocol || (c.BaseURL != "" && c.BaseURL != p.BaseURL) {
				return Config{}, errors.New("预设的地址和协议固定，使用其他地址请切换到自定义 API")
			}
			c.BaseURL = p.BaseURL
		}
		return c, nil
	}
	return Config{}, errors.New("请选择支持的 API 服务")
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
func (c Config) endpoint() string {
	suffix := protocolPaths[c.Protocol]
	if strings.HasSuffix(c.BaseURL, suffix) {
		return c.BaseURL
	}
	return c.BaseURL + suffix
}

// CacheID binds reusable results to a provider, protocol, endpoint and model.
func (c Config) CacheID() string {
	normalized, err := Normalize(c)
	if err != nil {
		return ""
	}
	normalized.BaseURL = normalized.endpoint()
	data, _ := json.Marshal(normalized)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
