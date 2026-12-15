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

// The review is a presentation layer over a narrower server-owned movement
// ticket. Read-only rows never become sources, even if their IDs are posted.
type autoReview struct {
	Ticket   string          `json:"ticket"`
	Expires  int64           `json:"expires"`
	Rows     []autoCandidate `json:"rows"`
	Warning  string          `json:"warning,omitempty"`
	Total    int             `json:"total"`
	Priority int             `json:"priority"`
	queue    []assessment.Evidence
	bySignal map[assessment.Evidence][]int
	offset   int
	model    string
	failures int
}

type autoUpdate struct {
	ID       string `json:"id"`
	AI       string `json:"ai"`
	Provider string `json:"provider"`
	Selected bool   `json:"selected"`
	Reason   string `json:"reason"`
}

type autoBatch struct {
	Updates   []autoUpdate `json:"updates"`
	Total     int          `json:"total"`
	Completed int          `json:"completed"`
	Warning   string       `json:"warning,omitempty"`
}

func (a *app) prepareReview(ctx context.Context) (*autoReview, error) {
	p, err := a.previewAuto(ctx)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.validAuto(p.Ticket) || ctx.Err() != nil {
		return nil, staleAuto
	}
	v := &autoReview{
		Ticket: p.Ticket, Expires: p.Expires, Warning: p.Warning,
		Rows:     make([]autoCandidate, 0, len(p.Items)),
		bySignal: make(map[assessment.Evidence][]int),
	}
	if p.Omitted > 0 {
		v.Warning += fmt.Sprintf("有 %d 项未进入常规清单，含重复或需单独核对的项目。", p.Omitted)
	}
	now := time.Now()
	included := a.addPlannedRowsLocked(v, p, now)
	a.addManualRowsLocked(v, p, included, now)
	v.prioritizeRecommendations()
	a.autoReview = v
	view := *v
	view.Rows = slices.Clone(v.Rows)
	return &view, nil
}

func (a *app) addPlannedRowsLocked(v *autoReview, p *autoPlan, now time.Time) map[string]bool {
	labelArtifactBatches(p.Items, now)
	included := map[string]bool{}
	for _, r := range p.Items {
		var g *organization
		if r.Kind == "temp" && a.organizer != nil {
			g = a.organizer.groups[r.ItemID]
		}
		item := a.items[r.ItemID]
		if g != nil && a.autoPlan != nil {
			if temp := a.autoPlan.sources[r.ID].temp; temp != nil {
				item.Files = temp.Files
			}
		}
		sig := explainCandidate(&r, item, g)
		if r.Kind == "cache" {
			included[r.ItemID] = true
		}
		v.add(r, item, sig, now)
	}
	return included
}

// Keep large non-candidates visible, separately from the executable list.
func (a *app) addManualRowsLocked(v *autoReview, p *autoPlan, included map[string]bool, now time.Time) {
	large := a.itemsLocked()
	slices.SortFunc(large, func(l, r advice.Item) int {
		if l.Size > r.Size {
			return -1
		}
		if l.Size < r.Size {
			return 1
		}
		return strings.Compare(l.ID, r.ID)
	})
	for _, item := range large {
		if reason := p.blocked[item.ID]; reason != "" {
			item.Active = reason
		}
		visible := item.Size >= 100_000_000 || item.Group == "worktree" || item.Group == "docker" ||
			item.ManualAllowed || p.blocked[item.ID] != ""
		if included[item.ID] || item.Size <= 0 || !visible {
			continue
		}
		v.add(manualRow(item), item, assessment.Anonymize(item), now)
	}
	if a.organizer != nil {
		for _, g := range a.organizer.groups {
			if g.Area != "temp" {
				continue
			}
			for _, m := range g.members {
				if m.Eligible || m.Size < 100_000_000 {
					continue
				}
				row := autoCandidate{
					ID: "temp-" + m.ID, Kind: "protected", ItemID: g.ID,
					Name: m.Name, Path: m.Path, Owner: g.Root + " · " + g.Title,
					Purpose: m.Purpose, Reason: m.Reason, Impact: tempHint(m.Purpose),
					Size: m.Size, Private: m.Private, Modified: m.Modified,
				}
				if m.Manual {
					row.Reason = "包含可能无法重建的内容，请在临时目录中单独核对。" + row.Reason
				}
				temp := g.temp[m.ID]
				item := advice.Item{Files: temp.Files}

				v.add(row, item, tempSignal(m.Purpose, m.Size, m.Private, temp.Unknown), now)
			}
		}
	}
}

// Evaluate selectable recommendations first. Once this prefix is complete,
// the UI can accept edits while explanations finish.
func (v *autoReview) prioritizeRecommendations() {
	var first, rest []assessment.Evidence
	for _, e := range v.queue {
		if slices.ContainsFunc(v.bySignal[e], func(n int) bool { return v.Rows[n].Selected }) {
			first = append(first, e)
		} else {
			rest = append(rest, e)
		}
	}
	v.Priority = len(first)
	v.queue = append(first, rest...)
	v.Total = len(v.queue)
}

// Caller holds a.mu. Never accept a stale review from an older scan.
func (a *app) validAuto(ticket string) bool {
	return a.autoPlan != nil && ticket != "" && a.autoPlan.Ticket == ticket && !a.busy && !a.last.Scanning && a.generation == a.autoPlan.revision && time.Now().Unix() < a.autoPlan.Expires
}

// One bounded request at a time, with cancellation between batches. A failed
// call is not retried. Cached decisions live only for this process and model.
func (a *app) assessNext(ctx context.Context, q request, client *http.Client) (autoBatch, error) {
	out := autoBatch{Updates: []autoUpdate{}}
	config, err := provider.Normalize(q.Config)
	if err != nil {
		return out, err
	}
	if !provider.ValidKey(q.Key) {
		return out, errors.New("请先输入 API Key")
	}
	if !a.reviewLock.TryLock() {
		return out, errors.New("另一项 AI 分析正在进行")
	}
	defer a.reviewLock.Unlock()
	model := config.CacheID()
	a.mu.Lock()
	v := a.autoReview
	if v == nil || v.Ticket != q.Confirm || !a.validAuto(q.Confirm) || (v.model != "" && v.model != model) {
		a.mu.Unlock()
		return out, staleAuto
	}
	v.model = model
	if model != a.autoModel || a.autoMemo == nil {
		a.autoModel = model
		a.autoMemo = make(map[assessment.Evidence]assessment.Result)
	}
	begin := v.offset
	end := begin
	var inputs []assessment.Evidence
	limit := v.Total
	if begin < v.Priority {
		limit = v.Priority
	}
	for end < limit && len(inputs) < 6 {
		sig := v.queue[end]
		if _, ok := a.autoMemo[sig]; !ok {
			inputs = append(inputs, sig)
		}
		end++
	}
	a.mu.Unlock()
	results, problem := assessment.Assess(ctx, config, q.Key, client, inputs)
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if a.autoReview != v || !a.validAuto(q.Confirm) {
		return out, staleAuto
	}
	for i, r := range results {
		if r.Summary != "" {
			a.autoMemo[inputs[i]] = r
		}
	}
	failedBatch := problem != nil && len(inputs) > 0 && len(results) == len(inputs) &&
		!slices.ContainsFunc(results, func(r assessment.Result) bool { return r.Summary != "" })
	if errors.Is(problem, provider.ErrDenied) || failedBatch {
		// Stop scheduling requests on a rejected key or a wholly unusable batch.
		end = v.Total
	}
	for _, s := range v.queue[begin:end] {
		decision, ok := a.autoMemo[s]
		if !ok {
			v.failures++
		}
		for _, idx := range v.bySignal[s] {
			r := &v.Rows[idx]
			if !ok || decision.Review {
				if r.Selected && ok {
					r.Reason = "AI 建议复核。" + r.Reason
				}
				r.Selected = false
			}
			if ok {
				r.AI, r.Provider, r.Method = decision.Summary, config.Provider, "generated"
			}
			out.Updates = append(out.Updates, autoUpdate{r.ID, r.AI, r.Provider, r.Selected, r.Reason})
		}
	}
	v.offset = end
	out.Total = v.Total
	out.Completed = end
	if v.failures > 0 {
		out.Warning = fmt.Sprintf("%d 组未完成 AI 评估，已取消这些项目的预选。", v.failures)
	}
	if errors.Is(problem, provider.ErrDenied) {
		out.Warning += provider.ErrDenied.Error()
	}
	return out, nil
}
