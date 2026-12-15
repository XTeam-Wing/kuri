package gui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"kuri/internal/advice"
	"kuri/internal/assessment"
	"kuri/internal/provider"
)

// Explicit, one-shot opt-in. Only the local snapshot contains the connection
// between the anonymous signals and the individual projects.
func (instance *app) startCloud(config provider.Config, key string, client *http.Client) error {
	config, err := provider.Normalize(config)
	if err != nil {
		return err
	}
	tag := config.CacheID()
	if !provider.ValidKey(key) {
		return errors.New("请输入有效的 API Key")
	}
	if !instance.reviewLock.TryLock() {
		return errors.New("正在处理其他 AI 请求")
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.last.Scanning || instance.busy {
		instance.reviewLock.Unlock()
		return errors.New("请等待扫描完成")
	}
	rows := instance.itemsLocked()
	slices.SortFunc(rows, func(a, b advice.Item) int { return strings.Compare(a.ID, b.ID) })
	inventory := map[assessment.Signal][]string{}
	existing := map[assessment.Signal]string{}
	var keys []assessment.Signal
	for _, item := range rows {
		if item.Size <= 0 || item.Purpose == "" {
			continue
		}
		s := assessment.Anonymize(item)
		if item.Provider == config.Provider && item.AICache == tag && assessment.Matches(item, item) {
			existing[s] = item.AI
		}
		if len(inventory[s]) == 0 {
			keys = append(keys, s)
		}
		inventory[s] = append(inventory[s], item.ID)
	}
	if instance.aiStop != nil {
		instance.aiStop()
	}
	ctx, cancel := context.WithTimeout(instance.base, 8*time.Minute)
	instance.aiStop = cancel
	instance.aiRevision++
	revision := instance.aiRevision
	instance.last.CloudError = ""
	instance.last.Analyzing = true
	instance.last.Model = config.Provider
	go func() {
		defer instance.reviewLock.Unlock()
		defer cancel()
		apply := func(s assessment.Signal, text string) {
			instance.mu.Lock()
			defer instance.mu.Unlock()
			if instance.aiRevision != revision {
				return
			}
			for _, id := range inventory[s] {
				item, ok := instance.items[id]
				if ok && assessment.Anonymize(item) == s {
					item.AI, item.Provider, item.Method, item.AICache = text, config.Provider, "generated", tag
					instance.items[id] = item
					instance.last.Model = config.Provider
				}
			}
		}
		var pending []assessment.Signal
		for _, s := range keys {
			if value := existing[s]; value != "" {
				apply(s, value)
			} else {
				pending = append(pending, s)
			}
		}
		// Allow two batches at once. A timeout affects that batch only. Never
		// retry a paid call automatically or keep scheduling on API rejection.
		var failed int
		var problem string
		type completion struct {
			signals []assessment.Signal
			values  []string
			err     error
		}
		done := make(chan completion, 2)
		running := 0
		for len(pending) > 0 || running > 0 {
			for running < 2 && len(pending) > 0 && ctx.Err() == nil {
				part := pending[:min(6, len(pending))]
				pending = pending[len(part):]
				running++
				go func() {
					values, err := assessment.Summarize(ctx, config, key, client, part)
					done <- completion{part, values, err}
				}()
			}
			if running == 0 {
				break
			}
			res := <-done
			running--
			if res.err != nil {
				if problem == "" {
					problem = res.err.Error()
				}
				for _, s := range res.signals {
					failed += len(inventory[s])
				}
				if errors.Is(res.err, provider.ErrDenied) {
					cancel()
				}
				continue
			}
			for i, value := range res.values {
				if value == "" {
					failed += len(inventory[res.signals[i]])
					continue
				}
				apply(res.signals[i], value)
			}
			instance.mu.Lock()
			if instance.aiRevision == revision {
				instance.saveScan()
			}
			instance.mu.Unlock()
		}
		for _, s := range pending {
			failed += len(inventory[s])
		}
		instance.mu.Lock()
		defer instance.mu.Unlock()
		if instance.aiRevision != revision {
			return
		}
		if failed > 0 {
			instance.last.CloudError = fmt.Sprintf("%d 项未通过云端复核，保留已有说明。%s", failed, problem)
		}
		instance.last.Analyzing = false
		instance.saveScan()
	}()
	return nil
}

func clearSummary(item *advice.Item) {
	item.AI, item.Provider, item.Method, item.AICache = "", "", "", ""
}
