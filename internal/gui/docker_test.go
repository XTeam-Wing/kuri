package gui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kuri/internal/advice"
	"kuri/internal/assessment"
	"kuri/internal/engine"
	"kuri/internal/engine/enginetest"
)

// Exercise the public engine scan against a synthetic socket. Keep fake
// volume names local, even in fixtures used by AI review tests.
func reviewVolumeFixture(t *testing.T) advice.Item {
	t.Helper()
	home := enginetest.Home(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("unexpected write")
		}
		switch r.URL.Path {
		case "/v1.44/system/df":
			fmt.Fprint(w, `{"LayersSize":0,"Volumes":[{"Name":"private-name_buildkit-state","CreatedAt":"2025-01-15T09:00:00Z","Labels":{"com.docker.compose.project":"private-project"},"UsageData":{"Size":28000000000,"RefCount":0}}]}`)
		case "/v1.44/volumes/private-name_buildkit-state":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
	})
	var item advice.Item
	engine.Scan(t.Context(), home, func(v advice.Item) { item = v })
	if item.ID == "" {
		t.Fatal("missing labelled volume")
	}
	return item
}

func TestDockerMetadataDoesNotReachCloud(t *testing.T) {
	home := enginetest.Home(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("unexpected write")
		}
		switch r.URL.Path {
		case "/v1.44/system/df":
			fmt.Fprint(w, enginetest.ComposeUsage)
		case "/v1.44/volumes":
			fmt.Fprint(w, `{"Volumes":[]}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
	})
	count := 0
	engine.Scan(t.Context(), home, func(raw advice.Item) {
		count++
		item := annotate(raw, time.Now())
		if item.ManualAllowed || item.Action != "reveal" {
			t.Fatal("volume acquired a filesystem action")
		}
		if assessment.Purpose(item) != engine.VolumePurpose(raw) {
			t.Fatal("lost volume purpose")
		}
		cloud, _ := json.Marshal(assessment.Anonymize(item))
		for _, forbidden := range []string{"sample-project", "second_project", "third-db", "buildkit-state", "registry-data", "unknown"} {
			if strings.Contains(string(cloud), forbidden) {
				t.Fatalf("local data in cloud payload %s", cloud)
			}
		}
	})
	if count != 5 {
		t.Fatalf("expected five volumes, got %d", count)
	}
}

func TestDockerRefreshKeepsPriorOnFailure(t *testing.T) {
	var failed atomic.Bool
	home := enginetest.Home(t, func(w http.ResponseWriter, r *http.Request) {
		if failed.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/v1.44/system/df":
			fmt.Fprint(w, `{"LayersSize":0,"Volumes":[{"Name":"demo_buildkit-state","UsageData":{"Size":500,"RefCount":0}}]}`)
		case "/v1.44/volumes":
			fmt.Fprint(w, `{"Volumes":[{"Name":"demo_buildkit-state","CreatedAt":"2025-05-01T15:04:05Z"}]}`)
		default:
			t.Error("unexpected endpoint")
		}
	})
	a := newApp(t.Context(), home, home)
	var i advice.Item
	engine.Scan(t.Context(), home, func(row advice.Item) { i = row })
	if i.ID == "" {
		t.Fatal("missing initial volume")
	}
	i.Size = 200
	i.AI, i.Method, i.Provider, i.AICache = "构建缓存可能需要重新下载。", "generated", "minimax", "sample"
	a.items[i.ID] = i
	if err := a.dockerRefresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := a.items[i.ID]; got.Size != 500 || got.VolumeCreated == 0 || got.Owner != "demo（推测）" || got.AI != i.AI || got.AICache != i.AICache {
		t.Fatalf("did not upgrade prior item %v", got)
	}
	failed.Store(true)
	if err := a.dockerRefresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a.items[i.ID].Size != 500 || !strings.Contains(a.last.Docker, "保留上次") {
		t.Fatal("lost last known data")
	}
}
