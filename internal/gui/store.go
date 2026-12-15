package gui

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kuri/internal/advice"
	"kuri/internal/assessment"
	"kuri/internal/provider"
)

const (
	snapshotFile = "last.json"
	historyFile  = "history.json"
)

func (instance *app) loadState() {
	readLocal(filepath.Join(instance.store, historyFile), &instance.history)
	readLocal(filepath.Join(instance.store, snapshotFile), &instance.last)
	if instance.last.Schema < 2 || instance.last.Schema > snapshotSchema {
		instance.last = snapshot{}
	}
	for _, item := range instance.last.Items {
		if instance.last.Schema != snapshotSchema {
			item = annotate(item, time.Now())
			item.ManualAllowed = advice.ManualAllowedAt(instance.home, item)
		}
		if item.Group == "worktree" && item.TreeCheck == "ignored" {
			item.Reason = strings.ReplaceAll(item.Reason, "已阻止整树移动", "删除整树会一并移除")
		}
		item.AI = assessment.WithoutEstimates(item.AI)
		if !assessment.Matches(item, item) {
			clearSummary(&item)
		}
		if (item.Action == "trash" || item.Branch != "") && item.Inode == 0 {
			instance.last = snapshot{}
			clear(instance.items)
			break
		}
		instance.items[item.ID] = item
	}
	instance.last.Scanning = false
	instance.last.Analyzing = false
	if !provider.Known(instance.last.Model) {
		instance.last.Model = ""
		instance.last.CloudError = ""
	}
}

func readLocal(path string, dest any) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	json.NewDecoder(io.LimitReader(file, 12<<20)).Decode(dest)
}

func (instance *app) persist(name string, data any) error {
	tmp, err := os.CreateTemp(instance.store, ".kuri-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = json.NewEncoder(tmp).Encode(data); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(instance.store, name))
}

// The caller holds mu when persisting scan results or changing history.
func (instance *app) saveScan() {
	instance.last.Items = instance.itemsLocked()
	if err := instance.persist(snapshotFile, instance.last); err != nil {
		instance.last.Error = "无法在本机保存本次扫描"
	}
}

func (instance *app) recordLocked(rec receipt) error {
	instance.history = append([]receipt{rec}, instance.history...)
	return instance.persist(historyFile, instance.history)
}
