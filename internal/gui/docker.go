package gui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"kuri/internal/advice"
	"kuri/internal/assessment"
	"kuri/internal/engine"
)

func (instance *app) dockerRefresh(ctx context.Context) error {
	if !instance.dockerLock.TryLock() {
		return fmt.Errorf("正在读取容器引擎")
	}
	defer instance.dockerLock.Unlock()
	instance.mu.Lock()
	generation := instance.generation
	blocked := instance.last.Scanning || instance.busy
	instance.mu.Unlock()
	if blocked {
		return fmt.Errorf("请等待当前任务完成")
	}
	items := []advice.Item{}
	status := engine.Scan(ctx, instance.home, func(item advice.Item) { items = append(items, item) })
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if generation != instance.generation || instance.busy || ctx.Err() != nil {
		return fmt.Errorf("扫描已更新")
	}
	if strings.HasPrefix(status, "无法读取") || strings.HasSuffix(status, "超时") {
		instance.last.Docker = status + "，保留上次统计。"
		instance.dockerAt = time.Time{}
		return nil
	}
	for n, row := range items {
		item := annotate(row, time.Now())
		if prev, ok := instance.items[item.ID]; ok && assessment.Matches(prev, item) {
			item.AI, item.Provider, item.Method, item.AICache = prev.AI, prev.Provider, prev.Method, prev.AICache
		}
		items[n] = item
	}
	for id, item := range instance.items {
		if item.Group == "docker" {
			delete(instance.items, id)
		}
	}
	for _, item := range items {
		instance.items[item.ID] = item
	}
	instance.dockerAt = time.Now()
	instance.last.Docker = status
	instance.saveScan()
	return nil
}
