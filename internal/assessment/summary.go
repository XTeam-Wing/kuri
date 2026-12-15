package assessment

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"kuri/internal/advice"
	"kuri/internal/provider"
)

// The outbound representation has no item IDs. Match the echoed category and
// the position within one small request, never a server-supplied local path.
const SummaryPrompt = `你为 macOS 磁盘整理工具撰写简体中文说明。下面的数组只包含通用用途和容量区间。逐项按输入顺序返回 JSON 数组，每项仅含两个字段，“用途”原样复制和“摘要”。不添加代码围栏。每个摘要只写一句，约三十到四十五个汉字，以句号结束。先具体说明这类文件的用途，再说明移走的代价或风险。容量只帮助理解重建代价，不要推测共享比例或可释放空间。项目工作副本要留意未提交的成果，依赖包提示重装的代价。未知任务不要推断具体用途。禁止出现数字、外文、文件名、路径、建议或操作指令。不要声称已有备份、已合并、闲置、一定能恢复、可以删除或确定释放空间。只描述一般影响，绝不声称知道当前运行状态。
`

// Discard stand-alone space comparisons. The model sees coarse buckets,
// while Kuri already has per-directory measurements in the local table.
func WithoutEstimates(text string) string {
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

func ValidText(text string) bool {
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

func Summarize(ctx context.Context, config provider.Config, key string, client *http.Client, batch []Signal) ([]string, error) {
	data, err := json.Marshal(batch)
	if err != nil {
		return nil, err
	}
	text, err := config.Complete(ctx, key, client, SummaryPrompt+string(data), 4800)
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
		row.Text = WithoutEstimates(row.Text)
		if row.Purpose == batch[n].Purpose && ValidText(row.Text) {
			out[n] = row.Text
		}
	}
	return out, nil
}

func Matches(old, item advice.Item) bool {
	return provider.Known(old.Provider) && old.Method == "generated" && ValidText(old.AI) && Anonymize(old) == Anonymize(item)
}

func Review(ctx context.Context, dataPoint Signal, config provider.Config, key string, client *http.Client) (string, error) {
	data, _ := json.Marshal(dataPoint)
	prompt := "你是 macOS 磁盘整理顾问。只根据匿名用途和容量区间，用一句简体中文说明这类数据的作用和移走后的影响。无法确认的用途请标明未知。不推测项目名、修改时间、备份或是否在用，不提供操作指令或删除建议，不估算实际释放量。纯文本，80字以内。\n" + string(data)
	text, err := config.Complete(ctx, key, client, prompt, 800)
	if err == nil && !ValidText(text) {
		return "", errors.New("复核结果无法验证，请参考本机判断")
	}
	return text, err
}
