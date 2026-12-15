package gui

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"kuri/internal/advice"
	"kuri/internal/tempfiles"
)

const (
	autoLimit    = 1000 // 1,000 opaque 22-character IDs fit the 32 KiB request limit.
	autoLifetime = 20 * time.Minute
)

var staleAuto = errors.New("清单或选择已变化，请重新生成并核对")

// Only these fields leave the server. Explanations, selection defaults and
// any other display changes on the returned copy cannot grant permissions.
type autoCandidate struct {
	Force    bool   `json:"force,omitempty"`
	batch    string // closed context label, never a path or name
	ID       string `json:"id"`
	ItemID   string `json:"itemID"`
	Kind     string `json:"kind"`
	Tag      string `json:"tag"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Owner    string `json:"owner"`
	Reason   string `json:"reason"`
	Purpose  string `json:"purpose"`
	Impact   string `json:"impact"`
	AI       string `json:"ai"`
	Provider string `json:"provider"`
	Method   string `json:"method"`
	Size     int64  `json:"size"`
	Private  int64  `json:"private"`
	Modified int64  `json:"modified"`
	Selected bool   `json:"selected"`
}

type autoPlan struct {
	Ticket   string          `json:"ticket"`
	Items    []autoCandidate `json:"items"`
	Expires  int64           `json:"expires"`
	Omitted  int             `json:"omitted"`
	Warning  string          `json:"warning"`
	revision int
	sources  map[string]autoSource
	blocked  map[string]string
}

// A source holds the original metadata, including the private artifact
// binding or temporary file stamp that a JSON request cannot reconstruct.
type autoSource struct {
	id    string
	item  *advice.Item
	file  *advice.Artifact
	temp  *tempfiles.Entry
	group string
	stamp [32]byte
}

func autoCache(item advice.Item) bool {
	return eligible(item) && !item.ManualAllowed && item.Action == "trash" &&
		(item.Group == "cache" || item.Group == "ai" || item.Group == "deps") &&
		(item.Profile == "safe" || item.Profile == "deep") && item.Unknown == 0 && item.Private > 0 &&
		item.Private <= item.Size && item.Inode != 0 && item.ID != ""
}

func autoTemp(e tempfiles.Entry) bool {
	return e.Eligible && !e.Manual && e.Private > 0 && e.Unknown == 0 && e.Private <= e.Size && e.Inode != 0 && e.ID != ""
}

func (s autoSource) candidate() autoCandidate {
	if t := s.temp; t != nil {
		return autoCandidate{Kind: "temp", ItemID: s.group, Tag: t.Kind, Name: filepath.Base(t.Path), Path: t.Path,
			Purpose: t.Purpose, Reason: t.Reason, Private: t.Private, Size: t.Size, Modified: t.Modified}
	}
	i := s.item
	if f := s.file; f != nil {
		return autoCandidate{Kind: "artifact", ItemID: i.ID, Tag: f.Kind, Name: filepath.Base(f.Relative), Path: filepath.Join(i.Path, f.Relative),
			Purpose: f.Kind, Reason: f.Reason, Private: f.Private, Size: f.Size, Modified: f.Modified}
	}
	return autoCandidate{Kind: "cache", ItemID: i.ID, Tag: i.Group, Name: i.Name, Path: i.Path, Purpose: i.Purpose,
		Reason: i.Reason, Impact: i.Impact, Private: i.Private, Size: i.Size, Modified: i.Modified}
}

type autoIdentity struct {
	device int32
	inode  uint64
}

func (s autoSource) identity() autoIdentity {
	if s.temp != nil {
		return autoIdentity{s.temp.Device, s.temp.Inode}
	}
	if s.file != nil {
		return autoIdentity{s.file.Device, s.file.Inode}
	}
	return autoIdentity{s.item.Device, s.item.Inode}
}

// Prefer a narrower review target over any enclosing directory. Apply the
// limit only after rejecting ambiguous paths, ancestors and inode aliases.
func (p *autoPlan) build(sources []autoSource) {
	type row struct {
		autoCandidate
		source autoSource
	}
	rows := make([]row, 0, len(sources))
	parents := map[string]bool{}
	for _, s := range sources {
		c := s.candidate()
		if !filepath.IsAbs(c.Path) || filepath.Clean(c.Path) != c.Path || c.Path == "/" || !utf8.ValidString(c.Path) ||
			strings.ContainsFunc(c.Path, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
			p.Omitted++
			continue
		}
		for parent := filepath.Dir(strings.ToLower(c.Path)); parent != "/" && !parents[parent]; parent = filepath.Dir(parent) {
			parents[parent] = true
		}
		rows = append(rows, row{c, s})
	}
	slices.SortFunc(rows, func(x, y row) int {
		if x.Private > y.Private {
			return -1
		}
		if x.Private < y.Private {
			return 1
		}
		return strings.Compare(x.Path, y.Path)
	})
	seen := map[autoIdentity]bool{}
	counts := map[string]int{}
	p.sources = make(map[string]autoSource)
	p.Items = []autoCandidate{}
	for _, r := range rows {
		path := strings.ToLower(r.Path)
		obj := r.source.identity()
		if parents[path] || seen[obj] || obj.inode == 0 || len(p.Items) >= autoLimit ||
			r.Kind == "cache" && counts["cache"] >= 256 || r.Kind == "temp" && counts["temp"] >= 100 {
			p.Omitted++
			continue
		}
		var nonce [16]byte
		rand.Read(nonce[:])
		r.ID = base64.RawURLEncoding.EncodeToString(nonce[:])
		seen[obj], parents[path] = true, true
		counts[r.Kind]++
		r.source.id = r.ID
		p.sources[r.ID] = r.source
		p.Items = append(p.Items, r.autoCandidate)
	}
}

// A newer preview supersedes even an in-flight one. Do not hold a.mu during
// Git or filesystem work. Temporary inventory is optional and never blocks
// ordinary cache review or causes a new scan by itself.
func (a *app) previewAuto(ctx context.Context) (*autoPlan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	if a.busy || a.last.Scanning {
		a.mu.Unlock()
		return nil, errors.New("请等待扫描或整理完成")
	}
	marker := &autoPlan{Expires: time.Now().Add(autoLifetime).Unix()}
	a.autoPlan = marker
	p := &autoPlan{revision: a.generation, blocked: map[string]string{}}
	var items []advice.Item
	for id, i := range a.items {
		if i.ID == id && (autoCache(i) || canReviewArtifacts(i)) {
			items = append(items, i)
		}
	}
	var sources []autoSource
	if o := a.organizer; o == nil || o.state.Scanning || o.state.Finished == 0 {
		p.Warning = "临时文件尚未完成归类，本次只核对常规项目和工作树产物。"
	} else {
		if o.state.Error != "" {
			p.Warning = o.state.Error
		}
		for gid, g := range o.groups {
			if g.Area != "temp" || gid == "" || gid != g.ID {
				continue
			}
			for id, e := range g.temp {
				if e.ID == id && autoTemp(e) {
					sources = append(sources, autoSource{group: gid, temp: &e})
				}
			}
		}
	}
	a.mu.Unlock()

	for _, item := range items {
		if ctx.Err() != nil {
			break
		}
		why := item.Context.Protection(time.Now())
		if why != "" {
			p.blocked[item.ID] = why
			p.Omitted++
			continue
		}
		if autoCache(item) {
			info, err := os.Lstat(item.Path)
			if err != nil || !item.SameDirectory(info) || advice.Check(ctx, a.home, item) != nil {
				p.Omitted++
				continue
			}
			sources = append(sources, autoSource{item: &item})
			continue
		}
		files, err := advice.Artifacts(ctx, a.home, item)
		if err != nil || len(files) == 0 {
			p.Omitted += item.ArtifactCount
			continue
		}
		for _, file := range files {
			sources = append(sources, autoSource{item: &item, file: &file})
		}
	}
	p.build(sources)
	bindErr := p.bindDeletes(ctx, a.home)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.autoPlan != marker || a.generation != p.revision || a.busy || a.last.Scanning {
		return nil, staleAuto
	}
	if err := ctx.Err(); err != nil {
		a.autoPlan = nil
		return nil, err
	}
	if bindErr != nil {
		a.autoPlan = nil
		return nil, bindErr
	}
	p.Ticket = randomID()
	p.Expires = time.Now().Add(autoLifetime).Unix()
	a.autoPlan = p
	view := *p
	view.Items = slices.Clone(p.Items)
	view.sources = nil
	return &view, nil
}
