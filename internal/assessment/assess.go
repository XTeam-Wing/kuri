// Package assessment turns local observations into anonymous labels and
// checks model responses before they can affect cleanup recommendations.
package assessment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"kuri/internal/provider"
)

// Review is a veto only. Apply it to an existing local recommendation, never
// use a model response to admit a new candidate or authorize a filesystem action.
type Result struct {
	Summary string
	Review  bool
}

const AssessmentPrompt = `评估磁盘整理候选项。输入是去标识的用途、来源类别、最近修改时间区间、文件类型和数量区间、版本状态、审核范围、重建成本与空间分布。同目录同类候选集中修改仅提示可能为批量产物，不能证明有其他副本。卷归属和引用仅指扫描时的状态，创建时间和最近修改均不能证明最后使用时间。操作为永久删除。严格按输入顺序返回等长 JSON 数组，每项仅含“序号”（从 1 递增的整数）、“用途”（原样复制）、“分类”（仅限“可重建”或“需复核”）、“摘要”。通过本机筛选的包管理器下载缓存、应用代码缓存、图形缓存及独占达1 GB的大型编译器缓存可重新生成，即使近期有更新也可考虑。其他缓存需至少七天未修改且确认可重建。批量下载的标准安装包和分片至少七天未修改、来源可信且可重新下载时才标为“可重建”。已忽略的单项下载文件不包含工作树其他修改。仅供核对、关联会话受保护、目标本身存在改动、证据不足或可能含唯一成果时始终标为“需复核”。涉及工作成果、环境依赖、持久数据、日志、归档或无法确定来源时标为“需复核”。空间大小不能证明能否重建。摘要依据最重要的证据，用一句简体中文概括用途和移走的代价或风险，以句号结尾，约三十至四十五字。摘要中不含数字、外文、指令、建议、路径或容量估计。不声称已备份、已合并、闲置、正在使用、可安全删除或一定能恢复。不输出解释或代码围栏。
`

var ErrInvalid = errors.New("部分 AI 评估未通过核对，这些项目需要手动复核")

func Assess(ctx context.Context, config provider.Config, key string, client *http.Client, input []Evidence) ([]Result, error) {
	out := make([]Result, len(input))
	for i := range out {
		out[i].Review = true
	}
	if len(input) == 0 {
		return out, nil
	}
	if len(input) > 6 {
		return out, ErrInvalid
	}
	for _, s := range input {
		if !s.Valid() {
			return out, ErrInvalid
		}
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	data, err := json.Marshal(input)
	if err != nil {
		return out, ErrInvalid
	}
	text, err := config.Complete(ctx, key, client, AssessmentPrompt+string(data), 4800)
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if err != nil {
		if errors.Is(err, provider.ErrDenied) {
			return out, provider.ErrDenied
		}
		return out, ErrInvalid
	}
	rows := assessmentRows(text)
	if len(rows) == 0 || len(rows) > len(input) {
		return out, ErrInvalid
	}
	var failed error
	for n, s := range input {
		if n >= len(rows) {
			failed = ErrInvalid
			break
		}
		r := assessmentFields(rows[n])
		if len(r) != 4 || string(r["序号"]) != strconv.Itoa(n+1) {
			failed = ErrInvalid
			continue
		}
		var purpose, kind, summary string
		if json.Unmarshal(r["用途"], &purpose) != nil || purpose != s.Purpose ||
			json.Unmarshal(r["分类"], &kind) != nil || (kind != "可重建" && kind != "需复核") ||
			json.Unmarshal(r["摘要"], &summary) != nil || !ValidText(summary) ||
			strings.Count(summary, "。") != 1 {
			failed = ErrInvalid
			continue
		}
		review := kind != "可重建" || !s.CanRecommend()
		for _, warning := range []string{"唯一副本", "无法重建", "不能重建", "不可重建", "无法恢复", "用途未知", "需复核"} {
			if strings.Contains(summary, warning) {
				review = true
				break
			}
		}
		out[n] = Result{Summary: summary, Review: review}
	}
	return out, failed
}

// Do not let a second occurrence of a key replace a previous classification.
// The same check applies to a JSON object wrapping the results array.
func assessmentFields(data []byte) map[string]json.RawMessage {
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, e := d.Token(); e != nil || tok != json.Delim('{') {
		return nil
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		k, e := d.Token()
		key, ok := k.(string)
		if e != nil || !ok || fields[key] != nil || len(fields) >= 4 {
			return nil
		}
		var raw json.RawMessage
		if d.Decode(&raw) != nil {
			return nil
		}
		fields[key] = raw
	}
	if tok, e := d.Token(); e != nil || tok != json.Delim('}') || d.Decode(new(json.RawMessage)) != io.EOF {
		return nil
	}
	return fields
}

func assessmentRows(text string) []json.RawMessage {
	// Some compatible gateways embed a thought block in the final text.
	// Ignore only complete, outer blocks. Never search reasoning for JSON.
	text = strings.TrimSpace(text)
	for _, tag := range []string{"think", "thinking"} {
		open, close := "<"+tag+">", "</"+tag+">"
		if strings.HasPrefix(text, open) {
			_, after, ok := strings.Cut(text, close)
			if !ok {
				return nil
			}
			text = strings.TrimSpace(after)
		}
		if strings.HasSuffix(text, close) {
			i := strings.LastIndex(text, open)
			if i < 0 {
				return nil
			}
			text = strings.TrimSpace(text[:i])
		}
	}
	if strings.HasPrefix(text, "```") && strings.HasSuffix(text, "```") && len(text) >= 6 {
		text = strings.TrimSpace(text[3 : len(text)-3])
		if len(text) >= 4 && strings.EqualFold(text[:4], "json") {
			text = strings.TrimSpace(text[4:])
		}
	}
	if len(text) > 32<<10 {
		return nil
	}
	if strings.HasPrefix(text, "{") {
		wrap := assessmentFields([]byte(text))
		if len(wrap) != 1 {
			return nil
		}
		for key, v := range wrap {
			switch key {
			case "results", "items", "data", "结果", "评估结果":
				text = string(v)
			default:
				return nil
			}
		}
	}
	var rows []json.RawMessage
	if json.Unmarshal([]byte(text), &rows) != nil {
		return nil
	}
	return rows
}
