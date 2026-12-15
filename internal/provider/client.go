package provider

import (
	"errors"
	"net/http"
	"strings"
	"time"
)

// ErrDenied indicates that further requests with the same configuration should stop.
var ErrDenied = errors.New("API 请求被拒绝，请检查密钥、模型权限、额度或调用频率")

// ValidKey checks only the credential format and never contacts a service.
func ValidKey(key string) bool {
	return len(key) >= 8 && len(key) <= 4096 && strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) < 0
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// NewClient bounds request duration and prevents credential-bearing redirects.
func NewClient() *http.Client {
	return &http.Client{Timeout: 70 * time.Second, CheckRedirect: noRedirect}
}

func (c Config) authenticate(req *http.Request, key string) {
	if c.Protocol == "anthropic" {
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}
}

// Keep the transport but never share cookies or send either key header
// to a redirect target, even with a caller-supplied HTTP client.
func boundedClient(client *http.Client) *http.Client {
	bounded := NewClient()
	if client != nil {
		bounded.Transport = client.Transport
		if client.Timeout > 0 && client.Timeout < bounded.Timeout {
			bounded.Timeout = client.Timeout
		}
	}
	return bounded
}
