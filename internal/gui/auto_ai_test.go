package gui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"kuri/internal/advice"
	"kuri/internal/assessment"
	"kuri/internal/provider"
)

const (
	assessmentFixtureKey = "fixture-test-secret"
	assessmentOne        = `{"序号":1,"用途":"编译器构建中间产物缓存","分类":"可重建","摘要":"用于复用编译结果，移走后需要重新编译。"}`
	assessmentTwo        = `{"序号":2,"用途":"工作树调试日志","分类":"需复核","摘要":"记录开发任务的运行情况，移走后可能丢失排查依据。"}`
)

func assessmentConfig() provider.Config {
	return provider.Config{Provider: "minimax", Model: "fixture-model"}
}

func assessmentInput() []assessment.Evidence {
	now := time.Unix(1770000000, 0)
	cache := advice.Item{Group: "cache", Icon: "go", Name: "Go 构建缓存 private-name", Path: "/private/hidden", Branch: "private-branch", Owner: "private-owner", ID: "not-for-upload", Size: 8000000000, Private: 300000000, Modified: now.Add(-7 * 24 * time.Hour).Unix(), Files: 459, Inode: 88, Risk: "low", Action: "trash", Profile: "safe"}
	row := autoCandidate{Kind: "cache", Size: cache.Size, Private: cache.Private, Modified: cache.Modified}
	task := advice.Item{Group: "worktree", Purpose: "前端界面回归 私密标题", Name: "私密名称", Path: "/private/demo", Changed: 1, Files: 2345, Branch: "feature-private", Profile: "blocked", Action: "reveal", ArtifactCount: 3, ArtifactBytes: 1000000}
	task.Context.Subject = "私密会话标题"
	task.Context.Commit = "private-commit"
	file := autoCandidate{Kind: "artifact", Name: "private-test.log", Tag: "日志", Owner: "private-owner", Modified: now.Add(-91 * 24 * time.Hour).Unix(), Size: 1000000, Private: 200000}
	return []assessment.Evidence{
		newAutoEvidence(row, cache, assessment.Anonymize(cache), now),
		newAutoEvidence(file, task, assessment.Signal{Purpose: autoArtifactLabel(file.Tag), Allocated: assessment.Band(file.Size), Exclusive: assessment.Band(file.Private)}, now),
	}
}

func TestAutoAssessDataBoundaryAndOutput(t *testing.T) {
	input := assessmentInput()
	reply := "[" + assessmentOne + "," + assessmentTwo + "]"
	for _, format := range []string{
		reply,
		"<think>private-thought []</think>\n```json\n" + reply + "\n```",
		"{\"results\":" + reply + "}<think>private-thought []</think>",
		"<thinking>omit</thinking>\n```JSON\n{\"结果\":" + reply + "}\n```",
	} {
		calls := 0
		client := &http.Client{Transport: reviewTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{assessmentFixtureKey, "private-name", "private-owner", "private-branch", "not-for-upload", "/private/hidden", "8000000000", "300000000", "private-commit", "私密", "feature-private", "private-test", "2345", "459", "1770000000"} {
				if strings.Contains(string(b), bad) {
					t.Fatal("unapproved outbound field")
				}
			}
			var req struct{ Input string }
			if json.Unmarshal(b, &req) != nil {
				t.Fatal("invalid request")
			}
			_, data, ok := strings.Cut(req.Input, "\n")
			var rows []map[string]string
			if !ok || json.Unmarshal([]byte(data), &rows) != nil || len(rows) != len(input) {
				t.Fatal("missing anonymized array")
			}
			for i, row := range rows {
				e := input[i]
				want := map[string]string{"用途": e.Purpose, "占用": e.Allocated, "独占": e.Exclusive, "来源类别": e.Origin, "距最近修改": e.Age, "文件类型": e.FileType, "文件数区间": e.Files, "审核范围": e.Scope, "重建成本": e.Recovery, "空间分布": e.Share}
				if e.Git != "" {
					want["版本状态"] = e.Git
				}
				if !reflect.DeepEqual(row, want) {
					t.Fatal("unexpected outbound representation")
				}
			}
			body, _ := json.Marshal(map[string]string{"output_text": format})
			return reviewResponse(200, string(body)), nil
		})}
		got, err := assessment.Assess(t.Context(), assessmentConfig(), assessmentFixtureKey, client, input)
		if err != nil || len(got) != 2 || calls != 1 || got[0].Review || !got[1].Review || got[0].Summary != "用于复用编译结果，移走后需要重新编译。" || !assessment.ValidText(got[1].Summary) {
			t.Fatalf("bad response %+v %v", got, err)
		}
	}
}

func TestAutoAssessFailClosedByPosition(t *testing.T) {
	for _, invalid := range []string{
		"null", "{}", assessmentOne,
		strings.Replace(assessmentTwo, `"序号":2`, `"序号":1`, 1),
		strings.Replace(assessmentTwo, `"序号":2`, `"序号":"2"`, 1),
		strings.Replace(assessmentTwo, "工作树调试日志", "编译器构建中间产物缓存", 1),
		strings.Replace(assessmentTwo, "需复核", "优先清理", 1),
		strings.Replace(assessmentTwo, `"分类":"需复核"`, `"分类":"需复核","分类":"可重建"`, 1),
		strings.Replace(assessmentTwo, `"分类":"需复核"`, `"分类":"可重建","权限":true`, 1),
		strings.Replace(assessmentTwo, "记录", "可以删除。记录", 1),
		strings.Replace(assessmentTwo, "记录", "执行命令", 1),
		strings.Replace(assessmentTwo, "记录", "/private/", 1),
		"",
	} {
		text := "[" + assessmentOne
		if invalid != "" {
			text += "," + invalid
		}
		text += "]"
		client := &http.Client{Transport: reviewTransport(func(r *http.Request) (*http.Response, error) {
			body, _ := json.Marshal(map[string]string{"output_text": text})
			return reviewResponse(200, string(body)), nil
		})}
		got, err := assessment.Assess(t.Context(), assessmentConfig(), assessmentFixtureKey, client, assessmentInput())
		if !errors.Is(err, assessment.ErrInvalid) || len(got) != 2 || got[0].Review || got[0].Summary == "" || got[1] != (assessment.Result{Review: true}) {
			t.Fatalf("mixed batch: %+v %v", got, err)
		}
	}
}

func TestAutoAssessRejectsUnsafeInput(t *testing.T) {
	client := &http.Client{Transport: reviewTransport(func(*http.Request) (*http.Response, error) { t.Fatal("network not allowed"); return nil, nil })}
	many := make([]assessment.Evidence, 7)
	for i := range many {
		many[i] = assessmentInput()[0]
	}
	bad := [][]assessment.Evidence{many}
	for _, field := range []string{"Purpose", "Allocated", "Exclusive", "Origin", "Age", "FileType", "Files", "Git", "Recovery", "Scope", "Share"} {
		row := assessmentInput()[0]
		reflect.ValueOf(&row).Elem().FieldByName(field).SetString("任意私密项目名称")
		bad = append(bad, []assessment.Evidence{row})
	}
	for _, input := range bad {
		got, err := assessment.Assess(t.Context(), assessmentConfig(), assessmentFixtureKey, client, input)
		if !errors.Is(err, assessment.ErrInvalid) || len(got) != len(input) {
			t.Fatal("input validation")
		}
		for _, r := range got {
			if r != (assessment.Result{Review: true}) {
				t.Fatal("invalid default")
			}
		}
	}
	if got, err := assessment.Assess(t.Context(), assessmentConfig(), assessmentFixtureKey, client, nil); err != nil || len(got) != 0 {
		t.Fatal("empty call")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := assessment.Assess(ctx, assessmentConfig(), assessmentFixtureKey, client, assessmentInput()); !errors.Is(err, context.Canceled) {
		t.Fatal("lost context")
	}
}

func TestAutoAssessRejectsUntrustedResponse(t *testing.T) {
	for _, payload := range []string{
		"denied", "malformed", "<think>[" + assessmentOne + "," + assessmentTwo + "]</think>",
		"[" + assessmentOne + "," + assessmentTwo + "]{}",
		"[" + assessmentOne + "," + assessmentTwo + "," + assessmentTwo + "]",
		"[" + assessmentTwo + "," + assessmentOne + "]",
		"{\"items\":[],\"items\":[" + assessmentOne + "," + assessmentTwo + "]}",
	} {
		client := &http.Client{Transport: reviewTransport(func(*http.Request) (*http.Response, error) {
			if payload == "denied" {
				return reviewResponse(401, "private-vendor-diagnostic"), nil
			}
			b, _ := json.Marshal(map[string]string{"output_text": payload})
			return reviewResponse(200, string(b)), nil
		})}
		got, err := assessment.Assess(t.Context(), assessmentConfig(), assessmentFixtureKey, client, assessmentInput())
		if err == nil || len(got) != 2 || strings.Contains(err.Error(), "private") || errors.Is(err, provider.ErrDenied) != (payload == "denied") {
			t.Fatalf("error propagation: %v", err)
		}
		for _, r := range got {
			if r != (assessment.Result{Review: true}) {
				t.Fatal("unsafe result")
			}
		}
	}
}

func TestAutoAssessConservativeOnConflict(t *testing.T) {
	b, _ := json.Marshal(map[string]string{"output_text": "[" + strings.Replace(assessmentOne, "需要重新编译", "可能无法恢复", 1) + "]"})
	client := &http.Client{Transport: reviewTransport(func(*http.Request) (*http.Response, error) { return reviewResponse(200, string(b)), nil })}
	got, err := assessment.Assess(t.Context(), assessmentConfig(), assessmentFixtureKey, client, assessmentInput()[:1])
	if err != nil || len(got) != 1 || !got[0].Review || got[0].Summary == "" {
		t.Fatalf("unresolved contradiction: %+v %v", got, err)
	}
}

func TestAutoEvidenceAgeAndEligibility(t *testing.T) {
	now := time.Unix(1770000000, 0)
	cache := advice.Item{Group: "cache", Name: "Go 构建缓存", Inode: 2, ID: "test", Profile: "safe", Risk: "low", Action: "trash", Size: 1e8, Private: 1e8}
	row := autoCandidate{Kind: "cache", Size: cache.Size, Private: cache.Private}
	for _, tc := range []struct {
		ago     time.Duration
		allowed bool
	}{
		{-time.Hour, false}, {time.Hour, false}, {7*24*time.Hour - time.Second, false}, {7 * 24 * time.Hour, true}, {90 * 24 * time.Hour, true},
	} {
		row.Modified = now.Add(-tc.ago).Unix()
		e := newAutoEvidence(row, cache, assessment.Anonymize(cache), now)
		if !e.Valid() || e.CanRecommend() != tc.allowed {
			t.Errorf("bad age gate %v: %+v", tc.ago, e)
		}
	}
	for _, f := range []func(*advice.Item){
		func(i *advice.Item) { i.Active = "会话置顶" },
		func(i *advice.Item) { i.Context.Pinned = true },
		func(i *advice.Item) { i.Context.LastActive = now.Unix() - 10 },
		func(i *advice.Item) { i.Name = "诊断日志" },
		func(i *advice.Item) { i.Group = "deps"; i.Name = "项目依赖" },
		func(i *advice.Item) { i.ManualAllowed = true },
	} {
		i := cache
		f(&i)
		if e := newAutoEvidence(row, i, assessment.Anonymize(i), now); !e.Valid() || e.CanRecommend() {
			t.Errorf("eligibility: %+v", e)
		}
	}
	row.Kind = "protected"
	if newAutoEvidence(row, cache, assessment.Anonymize(cache), now).CanRecommend() {
		t.Fatal("protected item selected")
	}
}

func TestAutoEvidenceFileBoundaries(t *testing.T) {
	now := time.Unix(1770000000, 0)
	tree := advice.Item{Group: "worktree", Branch: "private", Profile: "blocked", Action: "reveal", ArtifactCount: 1, ArtifactBytes: 1e8, Purpose: "测试"}
	row := autoCandidate{Kind: "artifact", Modified: now.Add(-10 * 24 * time.Hour).Unix(), Size: 1e8, Private: 1e8}
	for _, tc := range []struct {
		name, tag string
		allow     bool
	}{
		{"trivy.db", "工具缓存", true}, {"unknown.db", "工具缓存", false}, {"unique.zip", "压缩包", false}, {"test.jsonl", "测试记录", false}, {"run.log", "日志", false}, {"local.whl", "下载包", false}, {"arbitrary.私密扩展", "其他", false},
	} {
		row.Name, row.Tag = tc.name, tc.tag
		e := newAutoEvidence(row, tree, assessment.Signal{Purpose: autoArtifactLabel(row.Tag), Allocated: assessment.Band(row.Size), Exclusive: assessment.Band(row.Private)}, now)
		if !e.Valid() || e.CanRecommend() != tc.allow || e.Files != "单个文件" || strings.Contains(e.FileType, "私密") {
			t.Errorf("unexpected metadata %+v", e)
		}
	}
	row.Kind = "temp"
	for _, tc := range []struct {
		tag, purpose string
		allow        bool
	}{
		{"应用缓存", "应用运行缓存", true}, {"构建产物", "程序编译中间文件", true}, {"构建产物", "构建或测试工作区", false}, {"日志", "程序日志", false},
	} {
		row.Tag = tc.tag
		e := newAutoEvidence(row, advice.Item{}, tempSignal(tc.purpose, row.Size, row.Private, 0), now)
		if !e.Valid() || e.CanRecommend() != tc.allow {
			t.Errorf("temporary item %+v", e)
		}
	}
}

func TestAutoAssessCannotPromoteProtected(t *testing.T) {
	input := assessmentInput()
	input[0].Scope = "仅供核对"
	body, _ := json.Marshal(map[string]string{"output_text": "[" + assessmentOne + "," + strings.Replace(assessmentTwo, "需复核", "可重建", 1) + "]"})
	client := &http.Client{Transport: reviewTransport(func(r *http.Request) (*http.Response, error) { return reviewResponse(200, string(body)), nil })}
	got, err := assessment.Assess(t.Context(), assessmentConfig(), assessmentFixtureKey, client, input)
	if err != nil || len(got) != 2 || !got[0].Review || !got[1].Review || got[1].Summary == "" {
		t.Fatalf("unexpected promotion %+v %v", got, err)
	}
}

func TestQuickSelection(t *testing.T) {
	now := time.Now()
	tree := advice.Item{Group: "worktree", Branch: "topic", Profile: "blocked", Action: "reveal", ArtifactCount: 4, ArtifactBytes: 90e6}
	old := now.Add(-8 * 24 * time.Hour).Unix()
	for _, tt := range []struct {
		name, tag, batch string
		at               int64
		want             bool
	}{
		{"tool-bin_1.7.2-4_amd64.deb", "下载包", assessment.BatchHour, old, true},
		{"package_01-2.2.0-py3-none-any.whl", "下载包", assessment.BatchDay, old, true},
		{"download.part", "下载分片", assessment.BatchDay, old, true},
		{"tool-bin_1.7.2-4_amd64.deb", "下载包", "", old, false},
		{"tool-bin_1.7.2-4_amd64.deb", "下载包", assessment.BatchHour, now.Unix(), false},
		{"tool.deb", "下载包", assessment.BatchHour, old, false},
		{"test.zip", "压缩包", assessment.BatchHour, old, false},
	} {
		r := autoCandidate{Kind: "artifact", Tag: tt.tag, Name: tt.name, Modified: tt.at, Size: 20e6, Private: 20e6, batch: tt.batch}
		sig := explainCandidate(&r, tree, nil)
		e := newAutoEvidence(r, tree, sig, now)
		if !e.Valid() || (r.Selected && e.CanRecommend()) != tt.want {
			t.Errorf("wrong suggestion for %s: %+v", tt.name, e)
		}
		dirty := tree
		dirty.Changed = 1
		if newAutoEvidence(r, dirty, sig, now).CanRecommend() != tt.want {
			t.Fatal("unrelated checkout changes affected a single ignored download")
		}
	}
	for _, name := range []string{"npm 下载缓存", "pip 下载缓存", "浏览器图形缓存"} {
		i := advice.Item{ID: "id", Name: name, Group: "cache", Action: "trash", Inode: 20, Size: 22e6, Private: 22e6, Risk: "review", Profile: "deep", Modified: now.Unix()}
		r := autoCandidate{Kind: "cache", Size: i.Size, Private: i.Private, Modified: i.Modified}
		if e := newAutoEvidence(r, i, assessment.Anonymize(i), now); !e.CanRecommend() {
			t.Errorf("eligible cache missed: %+v", e)
		}
	}
}

func TestLargeCompilerCacheAndScope(t *testing.T) {
	now := time.Now()
	item := advice.Item{ID: "id", Name: "Go 构建缓存", Group: "cache", Icon: "go", Action: "trash", Inode: 9, Size: 2e9, Private: 2e9, Risk: "review", Profile: "deep", Modified: now.Unix()}
	r := autoCandidate{Kind: "cache", Size: item.Size, Private: item.Private, Modified: item.Modified}
	if !newAutoEvidence(r, item, assessment.Anonymize(item), now).CanRecommend() {
		t.Fatal("large verified compiler cache missing")
	}
	r.Kind = "protected"
	if newAutoEvidence(r, item, assessment.Anonymize(item), now).CanRecommend() {
		t.Fatal("protected cache selected")
	}
}
