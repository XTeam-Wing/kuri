package gui

import (
	"path/filepath"
	"syscall"

	"kuri/internal/advice"
)

// Rescan older snapshots to remove legacy process-based exclusions.
const snapshotSchema = 8

type snapshot struct {
	CloudError string        `json:"cloudError,omitempty"`
	Schema     int           `json:"schema"`
	Model      string        `json:"model"`
	Analyzing  bool          `json:"analyzing"`
	Reused     int           `json:"reused"`
	Duration   int64         `json:"durationMs"`
	Items      []advice.Item `json:"items"`
	Started    int64         `json:"started"`
	Finished   int64         `json:"finished"`
	Scanning   bool          `json:"scanning"`
	Error      string        `json:"error,omitempty"`
	Docker     string        `json:"docker"`
}

// The live panel counts only this scan's observations. An older snapshot
// can stay visible on the details page without inflating the live totals.
type scanMetric struct {
	Group   string `json:"group"`
	Size    int64  `json:"size"`
	Private int64  `json:"private"`
	Files   int64  `json:"files"`
	Host    bool   `json:"host,omitempty"`
}

func (instance *app) itemsLocked() []advice.Item {
	result := make([]advice.Item, 0, len(instance.items))
	for _, item := range instance.items {
		result = append(result, item)
	}
	return result
}

func disk(home string) (uint64, uint64) {
	var stat syscall.Statfs_t
	if syscall.Statfs(home, &stat) != nil {
		return 0, 0
	}
	return stat.Blocks * uint64(stat.Bsize), stat.Bavail * uint64(stat.Bsize)
}

type state struct {
	ScanItems []scanMetric `json:"scanItems"`
	snapshot
	Free     uint64    `json:"free"`
	Capacity uint64    `json:"capacity"`
	Home     string    `json:"home"`
	Busy     bool      `json:"busy"`
	History  []receipt `json:"history"`
}

func (instance *app) state() state {
	instance.mu.Lock()
	defer instance.mu.Unlock()
	total, free := disk(instance.home)
	current := state{
		snapshot: instance.last,
		Capacity: total,
		Free:     free,
		Home:     instance.home,
		Busy:     instance.busy,
		History:  append([]receipt{}, instance.history...),
	}
	current.Items = instance.itemsLocked()
	if current.Scanning {
		current.ScanItems = make([]scanMetric, 0, len(instance.scanningItems))
		for _, i := range instance.scanningItems {
			current.ScanItems = append(current.ScanItems, scanMetric{
				Group: i.Group, Size: i.Size, Private: i.Private, Files: i.Files,
				Host: i.Group == "docker" && filepath.Base(i.Path) == "data.img",
			})
		}
	}
	return current
}
