package scan

// Only hard-linked files require bookkeeping. Drop the record as soon as
// all links are represented by the current subtree.
type links struct {
	size, private int64
	count, total  uint32
}

type aggregate struct {
	Entry
	open        map[uint64]links
	directFiles int
}

func leaf(size, private, modified int64, count uint32) Entry {
	e := Entry{Files: 1, Size: size, Modified: modified}
	if private < 0 || private > size {
		e.Unknown = size
	} else if count == 1 {
		e.Private = private
	}
	return e
}

func (a *aggregate) addFile(f Entry, ino uint64, count uint32, private int64) {
	a.directFiles++
	a.Size += f.Size
	a.Unknown += f.Unknown
	a.Private += f.Private
	a.Files++
	a.Modified = max(a.Modified, f.Modified)
	if count > 1 {
		a.addLinks(ino, links{f.Size, private, 1, count})
	}
}

func (a *aggregate) addLinks(ino uint64, l links) {
	if a.open == nil {
		a.open = make(map[uint64]links)
	}
	if seen, ok := a.open[ino]; ok {
		a.Files--
		a.Size -= l.size
		if l.private < 0 || l.private > l.size {
			a.Unknown -= l.size
		}
		seen.count += l.count
		if seen.count >= seen.total {
			if seen.private >= 0 && seen.private <= seen.size {
				a.Private += seen.private
			}
			delete(a.open, ino)
			return
		}
		l = seen
	}
	a.open[ino] = l
}

func (a *aggregate) merge(b aggregate) {
	a.Size += b.Size
	a.Private += b.Private
	a.Unknown += b.Unknown
	a.Files += b.Files
	a.Modified = max(a.Modified, b.Modified)
	a.Errors += b.Errors
	// Move the smaller map into the larger one, independent of traversal order.
	if len(b.open) > len(a.open) {
		b.open, a.open = a.open, b.open
	}
	for ino, l := range b.open {
		a.addLinks(ino, l)
	}
}
