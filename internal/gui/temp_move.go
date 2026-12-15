package gui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"kuri/internal/tempfiles"
)

func trustedParent(roots []tempfiles.Root, dir string) bool {
	for _, r := range roots {
		if r.Path == dir && tempfiles.ValidateRoot(r) {
			return true
		}
	}
	return false
}

func sameTemp(e tempfiles.Entry) bool {
	info, err := os.Lstat(e.Path)
	if err != nil || info.IsDir() != e.Dir || (!e.Dir && !info.Mode().IsRegular()) {
		return false
	}
	st := info.Sys().(*syscall.Stat_t)
	return st.Dev == e.Device && st.Ino == e.Inode && st.Uid == uint32(os.Getuid()) && (e.Dir || st.Nlink == 1)
}

func (a *app) selectTemp(q request, manual bool) ([]tempfiles.Entry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.organizer == nil || a.busy || a.last.Scanning || len(q.IDs) < 1 || len(q.IDs) > 100 {
		return nil, staleGroup
	}
	g := a.organizer.groups[q.ID]
	if g == nil || g.Area != "temp" || q.Confirm == "" {
		return nil, staleGroup
	}
	if manual {
		p := g.single
		if p == nil || len(q.IDs) != 1 || q.IDs[0] != p.ID || p.Ticket != q.Confirm || p.Path != q.Path || p.Basename != q.Name || time.Now().After(p.expires) {
			return nil, staleGroup
		}
	} else if q.Path != "" || q.Name != "" || g.ticket != q.Confirm || time.Now().After(g.expires) {
		return nil, staleGroup
	}
	seen := map[string]bool{}
	var selection []tempfiles.Entry
	for _, id := range q.IDs {
		e, ok := g.temp[id]
		if seen[id] || !ok || (manual && (!e.Manual || e.Eligible || !e.Dir || e.Path != q.Path)) || (!manual && (!e.Eligible || e.Manual)) {
			return nil, staleGroup
		}
		seen[id] = true
		selection = append(selection, e)
	}
	a.resetOrganizer()
	a.manual = nil
	a.pending, a.artifactPlan = nil, nil
	a.artifactRun = artifactProgress{ticket: q.Confirm}
	a.busy = true
	return selection, nil
}

func (a *app) moveTemp(ctx context.Context, q request, manual bool) (outcome, error) {
	result := outcome{Failed: []string{}}
	selected, err := a.selectTemp(q, manual)
	if err != nil {
		return result, err
	}
	defer func() {
		a.mu.Lock()
		a.busy = false
		a.artifactRun = artifactProgress{}
		a.mu.Unlock()
		a.organize(true)
	}()
	roots := a.tempRoots()
	check := tempfiles.Check
	if manual {
		check = tempfiles.CheckManual
	}
	for n, e := range selected {
		a.mu.Lock()
		a.artifactRun.Checked, a.artifactRun.Moved = n, result.Moved
		stopping := a.artifactRun.Stopping
		a.mu.Unlock()
		if ctx.Err() != nil || stopping {
			result.Failed = append(result.Failed, fmt.Sprintf("已停止，剩余 %d 项未处理。", len(selected)-n))
			break
		}
		name := filepath.Base(e.Path)
		if err = check(ctx, roots, e); err != nil || !sameTemp(e) || ctx.Err() != nil {
			result.Failed = append(result.Failed, name+" · 内容、归属或位置有变化，已跳过。")
			continue
		}
		dst, err := a.move(e.Path)
		if err != nil {
			result.Failed = append(result.Failed, name+" · 未能确认移动，请在访达中核对。")
			continue
		}
		result.Moved++
		rec := receipt{ID: randomID(), Name: "临时项 · " + name, Path: e.Path, Destination: dst, Private: e.Private, Size: e.Size,
			When: time.Now().Unix(), Inode: e.Inode, Temporary: true, Artifact: !e.Dir}
		a.mu.Lock()
		err = a.recordLocked(rec)
		a.mu.Unlock()
		if err != nil {
			result.Failed = append(result.Failed, "未能保存恢复记录，请在访达中查看废纸篓。已停止处理。")
			break
		}
	}
	return result, nil
}
