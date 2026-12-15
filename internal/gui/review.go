package gui

import (
	"context"
	"errors"

	"kuri/internal/assessment"
	"kuri/internal/provider"
)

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
	if !provider.ValidKey(input.Key) {
		return nil, errors.New("请输入有效的 API Key")
	}
	response, err := assessment.Review(ctx, assessment.Anonymize(item), input.Config, input.Key, provider.NewClient())
	return map[string]string{"text": response}, err
}
