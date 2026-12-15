package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"kuri/internal/advice"
	"kuri/internal/desktop"
	"kuri/internal/localmodel"
	"kuri/internal/tempfiles"
)

// Group summaries are separate from the normal cleanup inventory. A parent
// repository, its worktrees and its ignored payloads must not be added up.
type groupSummary struct {
	ID            string `json:"id"`
	Area          string `json:"area"`
	Title         string `json:"title"`
	Subtitle      string `json:"subtitle"`
	Root          string `json:"root"`
	Kind          string `json:"kind"`
	Reason        string `json:"reason"`
	AI            string `json:"ai"`
	Provider      string `json:"provider"`
	Method        string `json:"method"`
	Count         int    `json:"count"`
	Eligible      int    `json:"eligible"`
	Manual        int    `json:"manual"`
	ManualBytes   int64  `json:"manualBytes"`
	Protected     int    `json:"protected"`
	Dirty         int    `json:"dirty"`
	Ignored       int    `json:"ignored"`
	Artifacts     int    `json:"artifacts"`
	Empty         int    `json:"empty"`
	Active        int    `json:"active"`
	Size          int64  `json:"size"`
	Private       int64  `json:"private"`
	ArtifactBytes int64  `json:"artifactBytes"`
}

type member struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Path          string `json:"path"`
	Kind          string `json:"kind"`
	Reason        string `json:"reason"`
	Branch        string `json:"branch"`
	Purpose       string `json:"purpose"`
	Head          string `json:"head"`
	Modified      int64  `json:"modified"`
	Size          int64  `json:"size"`
	Private       int64  `json:"private"`
	Eligible      bool   `json:"eligible"`
	Manual        bool   `json:"manual"`
	Warning       string `json:"warning"`
	Active        bool   `json:"active"`
	TreeID        string `json:"treeID"`
	ArtifactBytes int64  `json:"artifactBytes"`
	Main          bool   `json:"main"`
	Dirty         bool   `json:"dirty"`
}

type organizeState struct {
	Scanning  bool           `json:"scanning"`
	Analyzing bool           `json:"analyzing"`
	Error     string         `json:"error"`
	Finished  int64          `json:"finished"`
	Groups    []groupSummary `json:"groups"`
}
type memberList struct {
	Ticket string   `json:"ticket"`
	Items  []member `json:"items"`
}
type organization struct {
	groupSummary
	members []member
	temp    map[string]tempfiles.Entry
	ticket  string
	expires time.Time
	single  *manualPermit
}
type organizer struct {
	cancel context.CancelFunc
	state  organizeState
	groups map[string]*organization
}

func (a *app) resetOrganizer() {
	if a.organizer != nil {
		a.organizer.cancel()
		a.organizer = nil
	}
}

// Both the view and its short-lived tickets belong to one in-memory scan.
// Do not persist temporary filenames, task prefixes or AI ranking inputs.
func (a *app) organize(refresh bool) organizeState {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.last.Scanning || a.busy {
		return organizeState{Scanning: true, Groups: []groupSummary{}}
	}
	if o := a.organizer; o != nil {
		if o.state.Scanning || (!refresh && time.Since(time.Unix(o.state.Finished, 0)) < 10*time.Minute) {
			view := o.state
			view.Groups = slices.Clone(view.Groups)
			return view
		}
		a.resetOrganizer()
	}
	ctx, cancel := context.WithCancel(a.base)
	o := &organizer{cancel: cancel, state: organizeState{Scanning: true, Groups: []groupSummary{}}}
	a.organizer = o
	go a.collectGroups(ctx, o, a.list())
	return o.state
}

func rootPaths(roots []tempfiles.Root) []string {
	var paths []string
	for _, r := range roots {
		paths = append(paths, r.Path)
	}
	return paths
}

func (a *app) collectGroups(ctx context.Context, o *organizer, items []advice.Item) {
	roots := a.tempRoots()
	var dirs []advice.WorkspaceEntry
	var entries []tempfiles.Entry
	var codeErr, tempErr error
	var wg sync.WaitGroup
	wg.Go(func() { dirs, codeErr = advice.Inventory(ctx, a.home, items) })
	wg.Go(func() { entries, tempErr = tempfiles.Scan(ctx, roots) })
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	usage := a.tempUsage(ctx, a.home, rootPaths(roots)...)
	groups := make(map[string]*organization)
	codeGroups(groups, dirs, items, usage)
	tempGroups(groups, roots, entries, usage)
	view := organizeState{Finished: time.Now().Unix(), Groups: []groupSummary{}}
	var warnings []string
	if codeErr != nil {
		warnings = append(warnings, "部分代码目录无法核对。")
	}
	if tempErr != nil || len(roots) < 2 {
		warnings = append(warnings, "部分临时目录无法核对。")
	}
	if usage == nil || !usage.Complete {
		warnings = append(warnings, "占用检查不完整，已暂停移动。")
	}
	view.Error = strings.Join(warnings, "")
	index := map[string]*organization{}
	inputs := []localmodel.Input{}
	for _, g := range groups {
		g.ID = randomID()
		index[g.ID] = g
		slices.SortFunc(g.members, compareMembers)
		inputs = append(inputs, g.insight(view.Finished))
		view.Groups = append(view.Groups, g.groupSummary)
	}
	slices.SortFunc(view.Groups, func(x, y groupSummary) int {
		if x.Area != y.Area {
			return strings.Compare(x.Area, y.Area)
		}
		if x.Size != y.Size {
			if x.Size > y.Size {
				return -1
			}
			return 1
		}
		return strings.Compare(x.Title, y.Title)
	})
	backend := localmodel.Detect(a.home, a.store)
	view.Analyzing = backend.Python != "" && len(inputs) > 0
	a.mu.Lock()
	if a.organizer != o || ctx.Err() != nil {
		a.mu.Unlock()
		return
	}
	o.groups, o.state = index, view
	a.mu.Unlock()
	if !view.Analyzing {
		return
	}
	for chunk := range slices.Chunk(inputs, 128) {
		err := backend.Generate(ctx, chunk, func(row localmodel.Output) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.organizer != o || row.Kind != "ranked" {
				return
			}
			for i := range o.state.Groups {
				g := &o.state.Groups[i]
				if row.ID == g.ID {
					g.AI, g.Method, g.Provider = row.Text, row.Kind, "qwen"
					break
				}
			}
		})
		if err != nil {
			break
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.organizer == o {
		o.state.Analyzing = false
	}
}

func compareMembers(x, y member) int {
	if x.Eligible != y.Eligible {
		if x.Eligible {
			return -1
		}
		return 1
	}
	if x.Manual != y.Manual {
		if x.Manual {
			return -1
		}
		return 1
	}
	if x.ArtifactBytes != y.ArtifactBytes {
		if x.ArtifactBytes > y.ArtifactBytes {
			return -1
		}
		return 1
	}
	if x.Private != y.Private {
		if x.Private > y.Private {
			return -1
		}
		return 1
	}
	if x.Size != y.Size {
		if x.Size > y.Size {
			return -1
		}
		return 1
	}
	if x.Modified != y.Modified {
		if x.Modified < y.Modified {
			return -1
		}
		return 1
	}
	return strings.Compare(x.Path, y.Path)
}

func (g *organization) add(m member) {
	g.members = append(g.members, m)
	g.Count++
	g.Size += m.Size
	if m.Eligible {
		g.Eligible++
		g.Private += m.Private
	} else if m.Manual {
		g.Manual++
		g.ManualBytes += m.Private
	} else {
		g.Protected++
	}
	if m.Dirty {
		g.Dirty++
	}
	if m.Active {
		g.Active++
	}
	if m.ArtifactBytes > 0 {
		g.Artifacts++
		g.ArtifactBytes += m.ArtifactBytes
	}
}

var staleGroup = errors.New("归类已更新，请重新核对这组项目")

func (a *app) openGroup(id string) (memberList, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.organizer == nil || a.busy || a.last.Scanning {
		return memberList{}, staleGroup
	}
	g := a.organizer.groups[id]
	if g == nil {
		return memberList{}, staleGroup
	}
	if g.Area == "temp" {
		g.ticket = randomID()
		g.expires = time.Now().Add(10 * time.Minute)
	}
	return memberList{Ticket: g.ticket, Items: g.members}, nil
}

func (a *app) revealMember(q request) error {
	if len(q.IDs) != 1 || q.Path != "" {
		return staleGroup
	}
	a.mu.Lock()
	if a.organizer == nil || a.organizer.groups[q.ID] == nil {
		a.mu.Unlock()
		return staleGroup
	}
	g := a.organizer.groups[q.ID]
	e, ok := g.temp[q.IDs[0]]
	a.mu.Unlock()
	if !ok {
		return staleGroup
	}
	if !trustedParent(a.tempRoots(), filepath.Dir(e.Path)) || !sameTemp(e) {
		return staleGroup
	}
	return desktop.Reveal(e.Path)
}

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
		if err = check(ctx, roots, e); err != nil || !sameTemp(e) {
			result.Failed = append(result.Failed, name+" · 内容、归属或位置有变化，已跳过。")
			continue
		}
		usage := a.tempUsage(ctx, a.home, rootPaths(roots)...)
		if usage == nil || !usage.Complete {
			result.Failed = append(result.Failed, fmt.Sprintf("占用检查未完成，已停止处理剩余 %d 项。", len(selected)-n))
			break
		}
		if why := usage.Reason(e.Path); why != "" {
			result.Failed = append(result.Failed, name+" · "+why)
			continue
		}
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
		a.history = append([]receipt{rec}, a.history...)
		err = a.persist("history.json", a.history)
		a.mu.Unlock()
		if err != nil {
			result.Failed = append(result.Failed, "未能保存恢复记录，请在访达中查看废纸篓。已停止处理。")
			break
		}
	}
	return result, nil
}
