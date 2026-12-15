package gui

import (
	"context"
	"errors"
	"path/filepath"

	"kuri/internal/provider"
)

const preferenceFile = "api-preferences.json"

// Store only public routing choices. No API key is part of this type.
// Keep preset destinations in the app, never in the preferences file.
func preference(c provider.Config) (provider.Config, error) {
	if c == (provider.Config{}) {
		return c, nil
	}
	if c.Provider == "" {
		return provider.Config{}, errors.New("请先选择 API 服务")
	}
	cfg, err := provider.Normalize(c)
	if err != nil {
		return provider.Config{}, err
	}
	if cfg.Provider != "custom" {
		cfg.BaseURL = ""
		cfg.Protocol = ""
	}
	return cfg, nil
}

func (a *app) preferences() provider.Config {
	var c provider.Config
	readLocal(filepath.Join(a.store, preferenceFile), &c)
	clean, _ := preference(c)
	return clean
}

func (a *app) savePreferences(q request) error {
	if q.Key != "" || q.Name != "" || q.ID != "" || q.Path != "" || len(q.IDs) > 0 || q.Confirm != "" {
		return errors.New("偏好设置仅支持服务、模型、协议与地址")
	}
	c, err := preference(q.Config)
	if err != nil {
		return err
	}
	if err = a.persist(preferenceFile, c); err != nil {
		return errors.New("无法保存 API 偏好设置")
	}
	return nil
}

func (a *app) testProvider(ctx context.Context, q request) error {
	if q.Provider == "" {
		return errors.New("请选择 API 服务")
	}
	if !a.reviewLock.TryLock() {
		return errors.New("请等待其他 AI 请求结束")
	}
	defer a.reviewLock.Unlock()
	// A connection test has no access to the inventory or user-provided prompt.
	_, err := q.Complete(ctx, q.Key, provider.NewClient(), "这是连接测试。请仅回复两个汉字：收到。", 512)
	return err
}

// Discovery uses only the explicitly chosen endpoint and key. It never
// reads the inventory or reuses a saved model.
func listModels(ctx context.Context, q request) (provider.Catalog, error) {
	if q.Model != "" || q.ID != "" || len(q.IDs) != 0 || q.Path != "" || q.Name != "" || q.Confirm != "" {
		return provider.Catalog{}, errors.New("获取模型时只需服务配置和 API Key")
	}
	return q.ListModels(ctx, q.Key, provider.NewClient())
}
