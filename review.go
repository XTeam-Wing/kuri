package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"kuri/internal/advice"
)

type signal struct {
	Purpose   string `json:"用途"`
	Allocated string `json:"占用"`
	Exclusive string `json:"独占"`
}

var errMiniDenied = errors.New("MiniMax 未完成复核，请确认密钥、额度或调用频率")

func band(bytes int64) string {
	switch {
	case bytes <= 0:
		return "零"
	case bytes < 10_000_000:
		return "不足10MB"
	case bytes < 100_000_000:
		return "10至100MB"
	case bytes < 1_000_000_000:
		return "100MB至1GB"
	case bytes < 10_000_000_000:
		return "1至10GB"
	default:
		return "至少10GB"
	}
}

func anonymize(item advice.Item) signal {
	s := signal{anonymousPurpose(item), band(item.Size), band(item.Private)}
	if item.Unknown > 0 || item.Group == "docker" {
		s.Exclusive = "未确定"
	}
	return s
}

func validKey(key string) bool {
	return len(key) >= 8 && len(key) <= 4096 && strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) < 0
}

func miniClient() *http.Client {
	return &http.Client{Timeout: 70 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
}

func (instance *app) review(ctx context.Context, input request) (any, error) {
	if !instance.reviewLock.TryLock() {
		return nil, errors.New("正在复核其他项目")
	}
	defer instance.reviewLock.Unlock()
	instance.mu.Lock()
	item, exists := instance.items[input.ID]
	instance.mu.Unlock()
	if !exists {
		return nil, errors.New("项目已更新，请重新查看")
	}
	if !validKey(input.Key) {
		return nil, errors.New("请输入有效的 MiniMax 国内站 API Key")
	}
	response, err := reviewOne(ctx, item, input.Key, miniClient())
	return map[string]string{"text": response}, err
}

func reviewOne(ctx context.Context, item advice.Item, key string, client *http.Client) (string, error) {
	data, _ := json.Marshal(anonymize(item))
	prompt := "你是 macOS 磁盘整理顾问。只根据匿名用途和容量区间，用一句简体中文说明这类数据的作用和移走后的影响。无法确认的用途请标明未知。不推测项目名、修改时间、备份或是否在用，不提供操作指令或删除建议，不估算实际释放量。纯文本，80字以内。\n" + string(data)
	text, err := miniRequest(ctx, key, client, prompt, 800)
	if err == nil && !safeCloudText(text) {
		return "", errors.New("复核结果无法验证，请参考本机判断")
	}
	return text, err
}

func miniRequest(ctx context.Context, key string, client *http.Client, prompt string, limit int) (string, error) {
	body, _ := json.Marshal(map[string]any{"model": "MiniMax-M4", "input": prompt, "reasoning": map[string]string{"effort": "low"}, "max_output_tokens": limit, "stream": false, "store": false})
	req, err := http.NewRequestWithContext(ctx, "POST", "https://api.minimax.cn/v1/responses", bytes.NewReader(body))
	if err != nil {
		return "", errors.New("无法准备请求")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("无法连接 MiniMax，请检查网络或稍后再试")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errMiniDenied
	}
	var payload struct {
		Text   string `json:"output_text"`
		Output []struct {
			Type    string
			Content []struct{ Type, Text string }
		}
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload) == nil {
		if strings.TrimSpace(payload.Text) != "" {
			return strings.TrimSpace(payload.Text), nil
		}
		for _, out := range payload.Output {
			if out.Type != "message" {
				continue
			}
			for _, part := range out.Content {
				if part.Type == "output_text" && part.Text != "" {
					return strings.TrimSpace(part.Text), nil
				}
			}
		}
	}
	return "", errors.New("未收到有效建议，已保留本机判断")
}
