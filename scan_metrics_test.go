package main

import (
	"encoding/json"
	"strings"
	"testing"

	"kuri/internal/advice"
)

func TestScanMetricsAreCurrentAndPathFree(t *testing.T) {
	a := &app{home: t.TempDir(), last: snapshot{Scanning: true}, items: map[string]advice.Item{"old": {Group: "cache", Size: 4000}}}
	if view := a.state(); view.ScanItems == nil || len(view.ScanItems) != 0 || len(view.Items) != 1 {
		t.Fatal("previous results counted before the first update")
	}
	a.scanningItems = map[string]advice.Item{
		"vm":     {Group: "docker", Path: "/private/example/vm/data.img", Size: 900, Private: 300, Files: 1},
		"volume": {Group: "docker", Path: "/private/example", Size: 500, Name: "private-name"},
		"tree":   {Group: "worktree", Path: "/private/project", Files: 32, Size: 100},
	}
	s := a.state()
	if len(s.ScanItems) != 3 {
		t.Fatal("missing live metrics")
	}
	var host, files int64
	for _, m := range s.ScanItems {
		if m.Host {
			host += m.Size
		}
		files += m.Files
	}
	if host != 900 || files != 33 {
		t.Fatal("engine and host totals mixed")
	}
	data, err := json.Marshal(s.ScanItems)
	if err != nil || strings.Contains(string(data), "/private") || strings.Contains(string(data), "private-name") {
		t.Fatal("live panel received a raw name")
	}
	a.last.Scanning = false
	if a.state().ScanItems != nil {
		t.Fatal("stale scan metrics after completion")
	}
}
