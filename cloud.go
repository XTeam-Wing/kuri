package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"kuri/internal/advice"
)

// The outbound representation has no item IDs. Match the echoed category and
// the position within one small request, never a server-supplied local path.
const instruction = `你为 macOS 磁盘整理工具撰写简体中文说明。下面的数组只包含通用用途和容量区间。逐项按输入顺序返回 JSON 数组，每项仅含两个字段，“用途”原样复制和“摘要”。不添加代码围栏。每个摘要只写一句，约三十到四十五个汉字，以句号结束。先具体说明这类文件的用途，再说明移走的代价或风险。容量只帮助理解重建代价，不要推测共享比例或可释放空间。项目工作副本要留意未提交的成果，依赖包提示重装的代价。未知任务不要推断具体用途。禁止出现数字、外文、文件名、路径、建议或操作指令。不要声称已有备份、已合并、闲置、一定能恢复、可以删除或确定释放空间。只描述一般影响，绝不声称知道当前运行状态。
`

// Discard stand-alone space comparisons. The model sees coarse buckets,
// while Kuri already has per-directory measurements in the local table.
func withoutEstimates(text string) string {
	text = strings.ReplaceAll(text, "；", "，")
	if !strings.HasSuffix(text, "。") {
		return text
	}
	parts := strings.Split(strings.TrimSuffix(text, "。"), "，")
	if len(parts) < 3 {
		return text
	}
	clean := parts[:1]
	for _, part := range parts[1:] {
		if strings.Contains(part, "共享空间") || strings.Contains(part, "独占空间") || strings.Contains(part, "共享占用") {
			continue
		}
		clean = append(clean, part)
	}
	return strings.Join(clean, "，") + "。"
}

func safeCloudText(text string) bool {
	if n := utf8.RuneCountInString(text); n < 6 || n > 100 || !strings.HasSuffix(text, "。") {
		return false
	}
	for _, r := range text {
		if !unicode.Is(unicode.Han, r) && !strings.ContainsRune("，。；、（）“”「」： ", r) {
			return false
		}
	}
	for _, bad := range []string{"建议", "放心", "直接删", "可删", "可以删", "可移除", "可以移除", "可清理", "无风险", "无影响", "已备份", "已合并", "未在使用", "已闲置", "立即", "一键", "执行", "命令", "请", "安全删除", "无需备份", "完全恢复", "已清理", "已删除"} {
		if strings.Contains(text, bad) {
			return false
		}
	}
	return true
}

func cloudBatch(ctx context.Context, config providerConfig, key string, client *http.Client, batch []signal) ([]string, error) {
	data, err := json.Marshal(batch)
	if err != nil {
		return nil, err
	}
	text, err := config.complete(ctx, key, client, instruction+string(data), 4800)
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(text, "```json"), "```"))
	var rows []struct {
		Purpose string `json:"用途"`
		Text    string `json:"摘要"`
	}
	if json.Unmarshal([]byte(text), &rows) != nil || len(rows) != len(batch) {
		return nil, errors.New("API 返回条目不完整")
	}
	out := make([]string, len(batch))
	for n, row := range rows {
		row.Text = withoutEstimates(row.Text)
		if row.Purpose == batch[n].Purpose && safeCloudText(row.Text) {
			out[n] = row.Text
		}
	}
	return out, nil
}

func cloudMatches(old, item advice.Item) bool {
	return knownProvider(old.Provider) && old.Method == "generated" && safeCloudText(old.AI) && anonymize(old) == anonymize(item)
}

// Explicit, one-shot opt-in. Only the local snapshot contains the connection
// between the anonymous signals and the individual projects.
func (instance *app) startCloud(config providerConfig, key string, client *http.Client) error {
	config, err := normalizeProvider(config)
	if err != nil {
		return err
	}
	tag := config.cacheID()
	if !validKey(key) {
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
	rows := instance.list()
	slices.SortFunc(rows, func(a, b advice.Item) int { return strings.Compare(a.ID, b.ID) })
	inventory := map[signal][]string{}
	existing := map[signal]string{}
	var keys []signal
	for _, item := range rows {
		if item.Size <= 0 || item.Purpose == "" {
			continue
		}
		s := anonymize(item)
		if item.Provider == config.Provider && item.AICache == tag && cloudMatches(item, item) {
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
		apply := func(s signal, text string) {
			instance.mu.Lock()
			defer instance.mu.Unlock()
			if instance.aiRevision != revision {
				return
			}
			for _, id := range inventory[s] {
				item, ok := instance.items[id]
				if ok && anonymize(item) == s {
					item.AI, item.Provider, item.Method, item.AICache = text, config.Provider, "generated", tag
					instance.items[id] = item
					instance.last.Model = config.Provider
				}
			}
		}
		var pending []signal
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
			signals []signal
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
					values, err := cloudBatch(ctx, config, key, client, part)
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
				if errors.Is(res.err, errCloudDenied) {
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
