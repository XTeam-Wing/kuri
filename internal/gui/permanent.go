package gui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"kuri/internal/advice"
	"kuri/internal/provider"
	"kuri/internal/removal"
	"kuri/internal/tempfiles"
)

// The browser can narrow a plan by ID, never supply a path, introduce an
// unreviewed item or change execution order. Validate all IDs before moving.
func (a *app) selectAuto(q request) ([]autoSource, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if q.Path != "" || q.Name != "permanent" || q.ID != "" || q.Key != "" || q.Config != (provider.Config{}) || len(q.AutoIDs) != 0 {
		return nil, staleAuto
	}
	selection, err := a.resolveAutoLocked(q.Confirm, q.IDs)
	if err != nil {
		return nil, err
	}
	a.startPermanentLocked(q.Confirm)
	return selection, nil
}

// Both ordinary and mixed confirmations must resolve opaque IDs against
// the original review. Inspection alone never consumes or widens the ticket.
func (a *app) resolveAutoLocked(ticket string, ids []string) ([]autoSource, error) {
	p := a.autoPlan
	if !a.validAuto(ticket) || len(ids) == 0 || len(ids) > len(p.Items) {
		return nil, staleAuto
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		if _, ok := p.sources[id]; !ok || wanted[id] {
			return nil, staleAuto
		}
		wanted[id] = true
	}
	selection := make([]autoSource, 0, len(ids))
	for _, c := range p.Items {
		if !wanted[c.ID] {
			continue
		}
		s := p.sources[c.ID]
		if s.id != c.ID {
			return nil, staleAuto
		}
		if e := s.temp; e != nil {
			if a.organizer == nil || a.organizer.state.Scanning || a.tempRoots == nil {
				return nil, staleAuto
			}
			g := a.organizer.groups[s.group]
			if g == nil || g.ID != s.group || g.Area != "temp" || g.temp[e.ID] != *e || !autoTemp(*e) {
				return nil, staleAuto
			}
		} else {
			current, ok := a.items[s.item.ID]
			if !ok || manualIdentity(current) != manualIdentity(*s.item) ||
				s.file == nil && !autoCache(current) || s.file != nil && !canReviewArtifacts(current) {
				return nil, staleAuto
			}
		}
		selection = append(selection, s)
	}
	if len(selection) != len(ids) {
		return nil, staleAuto
	}
	return selection, nil
}

func (a *app) startPermanentLocked(ticket string) {
	a.forcePlan, a.pending, a.artifactPlan, a.manual = nil, nil, nil, nil
	a.resetOrganizer()
	a.busy = true
	a.artifactRun = artifactProgress{ticket: ticket}
}

func (a *app) moveAuto(ctx context.Context, q request) (outcome, error) {
	selection, err := a.selectAuto(q)
	if err != nil {
		return outcome{Failed: []string{}}, err
	}
	return a.executePermanent(ctx, nil, selection), nil
}

// Run the complete confirmed list under one progress ticket, one stop
// flag and one release. Automatic targets never enter the force path.
func (a *app) executePermanent(ctx context.Context, manual []forceTarget, ordinary []autoSource) outcome {
	defer a.release()
	result := outcome{Failed: []string{}}
	var roots []tempfiles.Root
	total := len(manual) + len(ordinary)
	for n := range total {
		a.mu.Lock()
		a.artifactRun.Checked, a.artifactRun.Moved = n, result.Moved
		stop := a.artifactRun.Stopping
		a.mu.Unlock()
		if stop || ctx.Err() != nil {
			result.Failed = append(result.Failed, fmt.Sprintf("已停止，剩余 %d 项未处理。", total-n))
			break
		}
		var rec receipt
		var err error
		var item *advice.Item
		var name string
		if n < len(manual) {
			t := manual[n]
			item, name = &t.item, t.item.Name
			rec, err = a.removeForceTarget(ctx, t)
		} else {
			if len(manual) > 0 && result.Moved == 0 {
				result.Failed = append(result.Failed, fmt.Sprintf("强制删除项目均未完成，已停止后续 %d 个常规项目。", len(ordinary)))
				break
			}
			s := ordinary[n-len(manual)]
			if s.temp != nil && roots == nil {
				roots = a.tempRoots()
			}
			item, name = s.item, s.candidate().Name
			rec, err = a.deleteAutoSource(ctx, s, roots)
		}
		if err != nil {
			result.Failed = append(result.Failed, name+" · "+err.Error())
			if errors.Is(err, removal.ErrPartial) {
				a.mu.Lock()
				a.last.Finished = 0
				a.saveScan()
				a.mu.Unlock()
				break
			}
			continue
		}
		result.Moved++
		if err := a.recordPermanent(item, rec); err != nil {
			result.Failed = append(result.Failed, "已永久删除，但记录未保存，已停止后续清理。")
			break
		}
	}
	return result
}

func (a *app) recordPermanent(item *advice.Item, rec receipt) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	err := a.recordLocked(rec)
	if item != nil {
		if _, ok := a.items[item.ID]; ok {
			delete(a.items, item.ID)
			if item.Group == "docker" {
				a.dockerAt = time.Time{}
			} else if !rec.Artifact {
				for id, child := range a.items {
					if child.Group != "docker" && strings.HasPrefix(child.Path, item.Path+"/") {
						delete(a.items, id)
					}
				}
			}
			a.last.Finished = 0
			a.saveScan()
		}
	}
	return err
}
