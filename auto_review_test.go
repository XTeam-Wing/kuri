package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuri/internal/advice"
)

func TestAutoReviewAndAnonymousClassification(t *testing.T) {
	a, tree, _ := autoMixedFixture(t)
	// Include a large labelled volume and a separately protected application.
	volume := dockerVolume{Name: "private-name_buildkit-state", CreatedAt: "2025-01-15T09:00:00Z"}
	volume.Labels.Project = "private-project"
	item := volume.describe(dockerItem(a.home, "volume:"+volume.Name, "未挂载卷 · "+volume.Name, "review", "", 28e9), "无容器引用。")
	a.items[item.ID] = item
	p, err := a.prepareReview(t.Context())
	if err != nil || p.Total < 4 || len(p.Rows) < 5 {
		t.Fatalf("unexpected preview err %v plan %+v", err, p)
	}
	var readOnly string
	for _, r := range p.Rows {
		if r.ItemID == item.ID {
			readOnly = r.ID
			if r.Owner != "private-project" || r.Kind != "protected" || r.Selected || r.Path != "" || !strings.Contains(r.Purpose, "BuildKit") {
				t.Fatalf("missing local evidence: %+v", r)
			}
		}
		if r.Kind == "artifact" && (r.ItemID != tree.ID || r.Owner == "" || r.Selected) {
			t.Fatal("worktree protections lost")
		}
	}
	if readOnly == "" {
		t.Fatal("missing volume")
	}
	if _, err = a.selectAuto(request{Name: "permanent", Confirm: p.Ticket, IDs: []string{readOnly}}); !errors.Is(err, staleAuto) {
		t.Fatal("a display row granted deletion permission")
	}
	calls := 0
	sawVolume := false
	client := &http.Client{Transport: reviewTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{a.home, tree.Path, "private-project", "private-name", "first.log", "second.zip", "2025-01-15", "28000000000", p.Ticket, "api-test-key"} {
			if strings.Contains(string(raw), name) {
				t.Fatal("raw data in outbound request")
			}
		}
		var payload struct{ Input string }
		if json.Unmarshal(raw, &payload) != nil {
			t.Fatal("invalid request")
		}
		var rows []map[string]string
		if json.Unmarshal([]byte(strings.TrimPrefix(payload.Input, autoInstruction)), &rows) != nil || len(rows) > 6 || len(rows) == 0 {
			t.Fatal("batch size or shape")
		}
		var output []map[string]any
		for idx, record := range rows {
			if record["用途"] == "容器构建中间数据卷" {
				sawVolume = true
				if record["容器引用"] != "统计时无引用" || record["归属依据"] != "项目标签" || record["距卷创建"] == "" || record["独占"] != "未确定" {
					t.Fatal("missing volume evidence")
				}
			}
			output = append(output, map[string]any{"序号": idx + 1, "用途": record["用途"], "分类": "可重建", "摘要": "用于保存中间产物，移走后可能增加重建成本。"})
		}
		ans, _ := json.Marshal(output)
		body, _ := json.Marshal(map[string]string{"output_text": string(ans)})
		return reviewResponse(200, string(body)), nil
	})}
	assess := func(p *autoReview) {
		q := request{providerConfig: providerConfig{Provider: "minimax", Model: "test-model"}, Key: "api-test-key", Confirm: p.Ticket}
		completed := 0
		for completed < p.Total {
			result, err := a.assessNext(t.Context(), q, client)
			if err != nil || result.Completed <= completed || result.Warning != "" {
				t.Fatalf("assessment %+v %v", result, err)
			}
			completed = result.Completed
			for _, it := range result.Updates {
				if it.Selected || it.AI == "" || it.Provider != "minimax" {
					t.Fatal("model escalated recent or protected content")
				}
			}
		}
	}
	assess(p)
	count := calls
	if count == 0 || !sawVolume {
		t.Fatal("missing AI analysis")
	}
	next, err := a.prepareReview(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.assessNext(t.Context(), request{providerConfig: assessmentConfig(), Key: "api-test-key", Confirm: p.Ticket}, client); !errors.Is(err, staleAuto) {
		t.Fatal("old plan accepted")
	}
	assess(next)
	if count != calls || len(a.history) != 0 {
		t.Fatal("repeated charge or implicit deletion")
	}
	if _, err := os.Stat(filepath.Join(tree.Path, ".local/outputs/second.zip")); err != nil {
		t.Fatal(err)
	}
}

func TestAutoUnavailableServicePreservesUserReview(t *testing.T) {
	a, _, _ := autoMixedFixture(t)
	p, err := a.prepareReview(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	bad := &http.Client{Transport: reviewTransport(func(*http.Request) (*http.Response, error) { return reviewResponse(401, "untrusted response"), nil })}
	got, err := a.assessNext(t.Context(), request{providerConfig: assessmentConfig(), Key: "api-test-key", Confirm: p.Ticket}, bad)
	if err != nil || got.Completed != got.Total || got.Warning == "" || strings.Contains(got.Warning, "untrusted") {
		t.Fatal("failure must stop further API calls and keep safe text")
	}
	for _, r := range got.Updates {
		if r.Selected || r.AI != "" {
			t.Fatal("preselected despite failure")
		}
	}
}

func TestAutomaticSelectionRequiresKnownRebuildableData(t *testing.T) {
	now := time.Now()
	i := advice.Item{Name: "Go 构建缓存", ID: "id", Inode: 8, Action: "trash", Group: "cache", Icon: "go", Files: 10, Size: 44e6, Private: 44e6, Modified: now.Add(-20 * 24 * time.Hour).Unix(), Risk: "low", Profile: "safe"}
	r := autoCandidate{ID: "c", Kind: "cache", Tag: "cache", Modified: i.Modified, Private: i.Private, Size: i.Size}
	s := explainCandidate(&r, i, nil)
	v := autoReview{bySignal: map[autoEvidence][]int{}}
	v.add(r, i, s, now)
	if !v.Rows[0].Selected {
		t.Fatal("old cache not selected")
	}
	r.Modified = now.Unix()
	v.add(r, i, s, now)
	if v.Rows[1].Selected {
		t.Fatal("recent data preselected")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a, _, _ := autoMixedFixture(t)
	if _, err := a.prepareReview(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled review issued")
	}
}

func TestPermanentReceiptCannotBeRestored(t *testing.T) {
	a, items := trashFixture(t)
	item := items[goCache]
	q := trashRequest(item)
	if _, err := a.trash(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	id := a.history[0].ID
	a.history[0].Permanent = true
	report := a.recovery()
	if report.Present != 0 || report.Private != 0 || report.Entries[0].Status != "permanent" {
		t.Fatal("included deletion in Trash estimate")
	}
	if a.restore(id) == nil {
		t.Fatal("restored permanent record")
	}
}

func TestReviewBatchEvidenceStaysAnonymous(t *testing.T) {
	now := time.Unix(1770000000, 0)
	r := autoCandidate{ItemID: "private-tree", Kind: "artifact", Tag: "压缩包", Path: "/private-tree/experiment/archive.zip", Name: "archive.zip", Modified: now.Add(-30 * 24 * time.Hour).Unix(), Size: 5000000, Private: 5000000}
	rows := []autoCandidate{r, r, r, r, r, r, r, r}
	rows[1].Path = "/private-tree/experiment/part2.zip"
	rows[2].Path = "/private-tree/experiment/part3.zip"
	rows[2].Modified += 3600
	rows[3].Path = "/private-tree/other/result.zip"
	rows[4].ItemID = "second-tree"
	rows[5].Tag = "日志"
	rows[6].Modified = now.Unix() + 10
	rows[7].Kind = "temp"
	labelArtifactBatches(rows, now)
	for i, row := range rows {
		if (i < 3 && row.batch != batchBands[1]) || (i >= 3 && row.batch != "") {
			t.Fatal("incorrect batch scope", i)
		}
	}
	v := autoReview{bySignal: map[autoEvidence][]int{}}
	item := advice.Item{Group: "worktree", Path: "/private-tree", Project: "private-project"}
	sig := explainCandidate(&rows[0], item, nil)
	v.add(rows[0], item, sig, now)
	if len(v.queue) != 1 || v.queue[0].Batch != batchBands[1] || v.Rows[0].Selected || v.queue[0].canRecommend() {
		t.Fatal("batch changed deletion authority")
	}
	b, _ := json.Marshal(v.queue)
	if strings.Contains(string(b), "private") || strings.Contains(string(b), "experiment") || strings.Contains(string(b), "archive.zip") || !strings.Contains(string(b), "同目录同类候选") {
		t.Fatal("unexpected batch evidence")
	}
	invalid := v.queue[0]
	invalid.Batch = "private-project"
	if invalid.valid() {
		t.Fatal("free text in evidence")
	}
}
