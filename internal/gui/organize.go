package gui

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"kuri/internal/advice"
	"kuri/internal/desktop"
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
	Hint          string `json:"hint,omitempty"`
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
	Scanning bool           `json:"scanning"`
	Error    string         `json:"error"`
	Finished int64          `json:"finished"`
	Groups   []groupSummary `json:"groups"`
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
	a.autoPlan = nil
	a.autoReview = nil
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
		// A tab switch reads the same inventory until a rescan, explicit
		// refresh or cleanup invalidates it. Move tickets expire independently.
		if o.state.Scanning || !refresh {
			view := o.state
			view.Groups = slices.Clone(view.Groups)
			return view
		}
		a.resetOrganizer()
	}
	ctx, cancel := context.WithCancel(a.base)
	o := &organizer{cancel: cancel, state: organizeState{Scanning: true, Groups: []groupSummary{}}}
	a.organizer = o
	go a.collectGroups(ctx, o, a.itemsLocked())
	return o.state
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
	groups := make(map[string]*organization)
	codeGroups(groups, dirs, items)
	tempGroups(groups, roots, entries)
	view := organizeState{Finished: time.Now().Unix(), Groups: []groupSummary{}}
	var warnings []string
	if codeErr != nil {
		warnings = append(warnings, "部分代码目录无法核对。")
	}
	if tempErr != nil || len(roots) < 2 {
		warnings = append(warnings, "部分临时目录无法核对。")
	}
	view.Error = strings.Join(warnings, "")
	index := map[string]*organization{}

	for _, g := range groups {
		g.ID = randomID()
		index[g.ID] = g
		slices.SortFunc(g.members, compareMembers)
		g.Hint = g.insight(view.Finished)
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
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.organizer == o && ctx.Err() == nil {
		o.groups, o.state = index, view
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
