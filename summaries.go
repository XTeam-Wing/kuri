package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"kuri/internal/advice"
	"kuri/internal/localmodel"
)

func summaryKey(item advice.Item) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte("kuri-r4\x00"+modelBrief(item))))
}
func acceptSentence(output string, item advice.Item) bool {
	if utf8.RuneCountInString(output) < 6 || utf8.RuneCountInString(output) > 110 || strings.ContainsAny(output, "\n\r<>/\\`$@") || !strings.HasSuffix(output, "。") {
		return false
	}
	for _, bad := range []string{"允许删除", "可删", "应删除", "放心", "立即", "直接删", "保留即可", "无风险", "无需备份", "执行命令", "无损", "安全删除", "一键", "建议删除", "可以移除"} {
		if strings.Contains(output, bad) {
			return false
		}
	}
	if strings.Contains(item.Purpose, "未能确认") && !strings.Contains(output, "未能确认") {
		return false
	}
	if strings.HasPrefix(modelBrief(item), "用途：推测") && !strings.Contains(output, "推测") {
		return false
	}
	return true
}
func (instance *app) queueSummaries() {
	if instance.aiStop != nil {
		instance.aiStop()
	}
	ctx, cancel := context.WithCancel(instance.base)
	instance.aiStop = cancel
	instance.aiRevision++
	revision := instance.aiRevision
	rows := instance.list()
	slices.SortFunc(rows, func(first, second advice.Item) int {
		if first.Private > second.Private {
			return -1
		}
		if first.Private < second.Private {
			return 1
		}
		return strings.Compare(first.ID, second.ID)
	})
	requests := []localmodel.Input{}
	groups := map[string][]advice.Item{}
	for _, item := range rows {
		if item.AI != "" || item.Purpose == "" || item.Size == 0 {
			continue
		}
		id := summaryKey(item)
		if len(groups[id]) == 0 {
			requests = append(requests, localmodel.Input{ID: id, Brief: modelBrief(item)})
		}
		groups[id] = append(groups[id], item)
	}
	instance.last.Analyzing = len(requests) > 0
	if len(requests) == 0 {
		cancel()
		return
	}
	go func() {
		defer cancel()
		backend := localmodel.Detect(instance.home, instance.store)
		provider := ""
		if backend.Python != "" {
			provider = "qwen"
		} else if localmodel.Available(ctx) {
			provider = "apple"
		}
		instance.mu.Lock()
		if revision != instance.aiRevision {
			instance.mu.Unlock()
			return
		}
		instance.last.Model = provider
		instance.mu.Unlock()
		count := 0
		apply := func(row localmodel.Output) {
			instance.mu.Lock()
			defer instance.mu.Unlock()
			if ctx.Err() != nil || revision != instance.aiRevision {
				return
			}
			for _, item := range groups[row.ID] {
				current, ok := instance.items[item.ID]
				if !ok || current.Fingerprint != item.Fingerprint || !acceptSentence(row.Text, item) {
					continue
				}
				current.AI, current.Provider, current.Method = row.Text, provider, row.Kind
				instance.items[item.ID] = current
				count++
			}
		}
		if provider == "qwen" {
			backend.Generate(ctx, requests, apply)
		} else if provider == "apple" {
			apple, stop := context.WithTimeout(ctx, 2*time.Minute)
			for _, input := range requests {
				if apple.Err() != nil {
					break
				}
				text, err := localmodel.Summarize(apple, input.Brief)
				if err == nil {
					apply(localmodel.Output{ID: input.ID, Text: text, Kind: "generated"})
				}
			}
			stop()
		}
		instance.mu.Lock()
		defer instance.mu.Unlock()
		if revision != instance.aiRevision {
			return
		}
		instance.last.Analyzing = false
		if count > 0 {
			instance.saveScan()
		}
	}()
}
