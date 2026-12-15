package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

func (c Config) payload(prompt string, limit int) []byte {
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

// Complete requests one non-streamed answer and returns final text only.
func (c Config) Complete(ctx context.Context, key string, client *http.Client, prompt string, limit int) (string, error) {
	c, err := Normalize(c)
	if err != nil {
		return "", err
	}
	if !ValidKey(key) || strings.Contains(c.Model, key) || strings.Contains(c.BaseURL, key) {
		return "", errors.New("请输入有效的 API Key")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(), bytes.NewReader(c.payload(prompt, limit)))
	if err != nil {
		return "", errors.New("无法准备 API 请求")
	}
	req.Header.Set("Content-Type", "application/json")
	c.authenticate(req, key)
	bounded := boundedClient(client)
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
		return "", ErrDenied
	case 400, 404, 405, 422:
		return "", fmt.Errorf("%w。请检查协议、模型 ID 或推理接入点和接口地址", ErrDenied)
	default:
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			return "", fmt.Errorf("%w。已阻止重定向，请直接填写最终地址", ErrDenied)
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

type contentPart struct {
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
			Content []contentPart
		}
		Content []contentPart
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
	appendText := func(parts []contentPart, kind string) {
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
		var parts []contentPart
		if json.Unmarshal(first.Message.Content, &parts) == nil {
			appendText(parts, "text")
		}
	}
	return strings.TrimSpace(result.String())
}
