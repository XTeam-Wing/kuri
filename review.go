package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"kuri/internal/advice"
)

type signal struct {
	Purpose   string `json:"用途"`
	Allocated string `json:"占用"`
	Exclusive string `json:"独占"`
}

var errCloudDenied = errors.New("API 请求被拒绝，请检查密钥、模型权限、额度或调用频率")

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
		return nil, errors.New("请输入有效的 API Key")
	}
	response, err := reviewOne(ctx, anonymize(item), input.providerConfig, input.Key, cloudClient())
	return map[string]string{"text": response}, err
}

func reviewOne(ctx context.Context, dataPoint signal, config providerConfig, key string, client *http.Client) (string, error) {
	data, _ := json.Marshal(dataPoint)
	prompt := "你是 macOS 磁盘整理顾问。只根据匿名用途和容量区间，用一句简体中文说明这类数据的作用和移走后的影响。无法确认的用途请标明未知。不推测项目名、修改时间、备份或是否在用，不提供操作指令或删除建议，不估算实际释放量。纯文本，80字以内。\n" + string(data)
	text, err := config.complete(ctx, key, client, prompt, 800)
	if err == nil && !safeCloudText(text) {
		return "", errors.New("复核结果无法验证，请参考本机判断")
	}
	return text, err
}
