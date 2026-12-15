//go:build darwin

package gui

import (
	"context"
	"errors"
	"time"

	"kuri/internal/advice"
	"kuri/internal/removal"
	"kuri/internal/scan"
	"kuri/internal/tempfiles"
)

func (s autoSource) target(home string) removal.Target {
	switch {
	case s.temp != nil:
		return removal.Temporary(*s.temp)
	case s.file != nil:
		return removal.Artifact(*s.item, *s.file)
	default:
		return removal.Cache(home, *s.item)
	}
}

func (p *autoPlan) bindDeletes(ctx context.Context, home string) error {
	preview, err := removal.NewPreview()
	if err != nil {
		return err
	}
	kept := p.Items[:0]
	for _, row := range p.Items {
		if err := ctx.Err(); err != nil {
			return err
		}
		s := p.sources[row.ID]
		stamp, err := preview.Fingerprint(ctx, s.target(home))
		if err != nil {
			delete(p.sources, row.ID)
			p.Omitted++
			continue
		}
		s.stamp = stamp
		p.sources[row.ID] = s
		kept = append(kept, row)
	}
	p.Items = kept
	return ctx.Err()
}

func (a *app) deleteAutoSource(ctx context.Context, s autoSource, roots []tempfiles.Root) (receipt, error) {
	c := s.candidate()
	rec := receipt{ID: randomID(), Path: c.Path, Name: c.Name, Size: c.Size, Private: c.Private, Inode: s.identity().inode, Permanent: true}
	switch {
	case s.temp != nil:
		t := s.temp
		if err := tempfiles.Check(ctx, roots, *t); err != nil || !sameTemp(*t) {
			return receipt{}, staleGroup
		}
		rec.Temporary, rec.Artifact, rec.Name = true, !t.Dir, "临时项 · "+c.Name
	case s.file != nil:
		// A single file needs no subtree scan. Revalidate its Git binding
		// and Codex session in the final check below, immediately before unlink.
		rec.Artifact, rec.Name = true, "工作树产物 · "+c.Name
	default:
		item := *s.item
		if !autoCache(item) || advice.Check(ctx, a.home, item) != nil {
			return receipt{}, staleAuto
		}
		meta, err := scan.Tree(ctx, item.Path, 0)
		if err != nil || !meta.Dir || meta.Device != item.Device || meta.Inode != item.Inode || meta.Errors != 0 ||
			meta.Size != item.Size || meta.Private != item.Private || meta.Unknown != 0 || meta.Files != item.Files || meta.Modified != item.Modified {
			return receipt{}, removal.ErrChanged
		}
		if err := a.recheck(ctx, item); err != nil {
			return receipt{}, err
		}
		if err := advice.Check(ctx, a.home, item); err != nil {
			return receipt{}, err
		}
	}
	finalCheck := func() error {
		switch {
		case s.temp != nil:
			if err := tempfiles.Check(ctx, roots, *s.temp); err != nil || !sameTemp(*s.temp) {
				return staleGroup
			}
		case s.file != nil:
			if err := a.checkSession(ctx, *s.item, s.item.Path); err != nil {
				return err
			}
			if err := advice.RecheckArtifact(ctx, a.home, *s.item, *s.file); err != nil {
				return err
			}
		default:
			if err := a.recheck(ctx, *s.item); err != nil {
				return err
			}
			if err := advice.Check(ctx, a.home, *s.item); err != nil {
				return err
			}
		}
		a.mu.Lock()
		stop := a.artifactRun.Stopping
		a.mu.Unlock()
		if stop {
			return errors.New("已停止，本项未删除")
		}
		return ctx.Err()
	}
	if err := s.target(a.home).Remove(ctx, s.stamp, finalCheck); err != nil {
		return receipt{}, err
	}
	rec.When = time.Now().Unix()
	return rec, nil
}
