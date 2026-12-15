package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kuri/internal/advice"
)

func TestDockerComposeEvidence(t *testing.T) {
	var usage dockerUsage
	input := `{"LayersSize":0,"Volumes":[
		{"Name":"dev_registry-data","CreatedAt":"2026-05-12T09:12:51Z","Labels":{"com.docker.compose.project":"sample-project","com.docker.compose.volume":"buildkit-state","com.example.unrelated":"sensitive-test"},"UsageData":{"Size":500,"RefCount":0}},
		{"Name":"second_project_registry-data","UsageData":{"Size":100,"RefCount":0}},
		{"Name":"third-db","Labels":{"com.docker.compose.project":"other","com.docker.compose.volume":"db"},"UsageData":{"Size":50,"RefCount":3}},
		{"Name":"fourth-db","Labels":{"com.docker.compose.project":"not valid","com.docker.compose.volume":"cache"},"UsageData":{"Size":10}},
		{"Name":"unknown","UsageData":{"Size":250000000,"RefCount":0}}
	]}`
	if err := json.Unmarshal([]byte(input), &usage); err != nil {
		t.Fatal(err)
	}
	items := map[int64]advice.Item{}
	usage.publish(t.TempDir(), time.Now(), func(raw advice.Item) {
		item := annotate(raw, time.Now())
		if item.Action != "reveal" || item.Group != "docker" || item.ManualAllowed || item.Private != 0 || item.Modified != 0 {
			t.Fatalf("unsafe metadata %+v", item)
		}
		if !strings.Contains(item.Reason, "最后使用时间") {
			t.Error("missing timestamp caveat")
		}
		items[item.Size] = item
		data, _ := json.Marshal(item)
		if strings.Contains(string(data), "sensitive-test") || strings.Contains(string(data), "not valid") {
			t.Error("unexpected label")
		}
		cloud, _ := json.Marshal(anonymize(item))
		for _, forbidden := range []string{"sample-project", "second_project", "third-db", "buildkit-state", "registry-data", "unknown"} {
			if strings.Contains(string(cloud), forbidden) {
				t.Fatalf("local data in cloud payload %s", cloud)
			}
		}
	})
	if len(items) != 5 {
		t.Fatalf("lost volume: %v", items)
	}
	build := items[500]
	if build.Owner != "sample-project" || !strings.Contains(build.Source, "Compose 逻辑卷 buildkit-state") || !strings.Contains(build.Reason, "创建于") || build.Purpose != buildVolume || anonymousPurpose(build) != "容器构建中间数据卷" {
		t.Fatalf("logical name must take precedence: %+v", build)
	}
	reg := items[100]
	if reg.Owner != "second_project（推测）" || reg.Purpose != registryVolume || !strings.Contains(reg.Source, "推测") || anonymousPurpose(reg) != "容器镜像仓库数据卷" {
		t.Fatalf("wrong attribution %+v", reg)
	}
	if active := items[50]; active.Risk != "keep" || !strings.Contains(active.Reason, "3 个容器") || active.Owner != "other" {
		t.Fatalf("active %+v", active)
	}
	if unknown := items[10]; unknown.Risk != "keep" || unknown.Owner != "" || !strings.Contains(unknown.Reason, "未报告") {
		t.Fatalf("unknown %+v", unknown)
	}
	if v := items[250000000]; v.Owner != "" || !strings.Contains(v.Source, "无可核实") || v.Purpose != genericVolume {
		t.Fatalf("unknown attribution %+v", v)
	}
}

func TestDockerEvidenceUsesOnlyNamedVolume(t *testing.T) {
	var calls atomic.Int32
	home := dockerFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" {
			t.Errorf("method %s", r.Method)
		}
		switch r.URL.Path {
		case "/v1.44/volumes/sample_buildkit-state":
			fmt.Fprint(w, `{"Name":"sample_buildkit-state","CreatedAt":"2026-03-22T17:00:01Z","Labels":{"other":"do-not-use"},"Mountpoint":"/sensitive/ignore"}`)
		case "/v1.44/volumes":
			var filters map[string][]string
			if json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters) != nil || strings.Join(filters["name"], "") != "sample_buildkit-state" || strings.Join(filters["dangling"], "") != "true" || len(filters) != 2 {
				t.Error("expected scoped filters")
			}
			fmt.Fprint(w, `{"Volumes":[{"Name":"sample_buildkit-state"}]}`)
		default:
			t.Errorf("unexpected route %s", r.RequestURI)
		}
	})
	root := filepath.Join(home, "Library/Application Support/Kiri")
	i := dockerItem(root, "volume:sample_buildkit-state", "未挂载卷 · sample_buildkit-state", "review", "legacy", 300)
	got, note := dockerEvidence(t.Context(), home, i)
	if got.ID != i.ID || got.Size != 300 || got.Owner != "sample（推测）" || !strings.Contains(got.Reason, "为 0") || !strings.Contains(note, "沿用") || got.Purpose != buildVolume {
		t.Fatalf("wrong evidence %+v %s", got, note)
	}
	data, _ := json.Marshal(got)
	if strings.Contains(string(data), "do-not-use") || strings.Contains(string(data), "sensitive") {
		t.Fatal("included unrelated metadata")
	}
	for _, other := range []advice.Item{
		dockerItem(root, "cache", "空闲构建缓存", "review", "", 10),
		dockerItem(root, "volume:../other", "未挂载卷 · ../other", "review", "", 10),
		dockerItem(root, "volume:other", "未挂载卷 · sample_buildkit-state", "review", "", 10),
		dockerItem(home, "volume:sample", "未挂载卷 · sample", "review", "", 10),
	} {
		if read, _ := dockerEvidence(t.Context(), home, other); read.Size != 10 {
			t.Error("aggregate usage changed")
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("made redundant requests: %d", calls.Load())
	}
}

func TestDockerReferencesCannotBeAssumed(t *testing.T) {
	home := dockerFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.44/volumes/fixture":
			fmt.Fprint(w, `{"Name":"fixture","Labels":{"com.docker.compose.volume":"registry-data","com.docker.compose.project":"alpha"}}`)
		case "/v1.44/volumes":
			fmt.Fprint(w, `{"Volumes":[{"Name":"fixture-other"}]}`)
		default:
			t.Error("unexpected request")
		}
	})
	i := dockerItem(filepath.Join(home, ".kiri"), "volume:fixture", "未挂载卷 · fixture", "review", "legacy", 500)
	got, _ := dockerEvidence(t.Context(), home, i)
	if got.Owner != "alpha" || got.Purpose != registryVolume || !strings.Contains(got.Reason, "无法确认零引用") {
		t.Fatalf("invalid claim: %+v", got)
	}
}

func TestDockerRefreshKeepsPriorOnFailure(t *testing.T) {
	var failed atomic.Bool
	home := dockerFixture(t, func(w http.ResponseWriter, r *http.Request) {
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
	i := dockerItem(filepath.Join(home, ".kiri"), "volume:demo_buildkit-state", "未挂载卷 · demo_buildkit-state", "review", "", 200)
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

func TestDockerEvidenceFreshReferenceAfterScan(t *testing.T) {
	home := dockerFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.44/volumes/cache":
			fmt.Fprint(w, `{"Name":"cache","CreatedAt":"2025-02-01T03:00:00Z"}`)
		case "/v1.44/volumes":
			var filters map[string][]string
			if json.Unmarshal([]byte(r.URL.Query().Get("filters")), &filters) != nil || strings.Join(filters["name"], ",") != "cache" {
				t.Error("missing name filter")
			}
			if strings.Join(filters["dangling"], "") == "true" {
				fmt.Fprint(w, `{"Volumes":[{"Name":"cache","CreatedAt":"2026-01-01T00:00:00Z"}]}`)
			} else {
				fmt.Fprint(w, `{"Volumes":[{"Name":"cache","CreatedAt":"2025-02-01T03:00:00Z"}]}`)
			}
		default:
			t.Error("unexpected request")
		}
	})
	i := dockerItem(filepath.Join(home, ".kiri"), "volume:cache", "未挂载卷 · cache", "review", "上次统计时容器引用数为 0。", 500)
	got, _ := dockerEvidence(t.Context(), home, i)
	if !strings.Contains(got.Reason, "仍有容器引用") || strings.Contains(got.Reason, "引用数为 0") {
		t.Fatal("did not detect changed reference")
	}
}

func TestDockerLargeVolumeMetadata(t *testing.T) {
	var requests atomic.Int32
	home := dockerFixture(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != "GET" {
			t.Error("write")
		}
		switch r.URL.Path {
		case "/v1.44/system/df":
			fmt.Fprint(w, `{"LayersSize":0,"Volumes":[
    {"Name":"demo_buildkit-state","UsageData":{"Size":250000000,"RefCount":0}},
    {"Name":"new_registry-data","UsageData":{"Size":150000000,"RefCount":0}},
    {"Name":"conflict","Labels":{"com.docker.compose.project":"expected"},"UsageData":{"Size":160000000,"RefCount":1}}]}`)
		case "/v1.44/volumes":
			fmt.Fprint(w, `{"Volumes":[
    {"Name":"demo_buildkit-state","CreatedAt":"2025-06-01T09:10:11Z","Labels":{"com.docker.compose.project":"example"},"UsageData":{"Size":4242,"RefCount":3}},
    {"Name":"new_registry-data","CreatedAt":"2999-01-02T01:02:03Z"},
    {"Name":"conflict","CreatedAt":"2025-01-09T00:00:00Z","Labels":{"com.docker.compose.project":"other"}}]}`)
		default:
			t.Error("unexpected endpoint")
		}
	})
	var found int
	dockerItems(t.Context(), home, func(i advice.Item) {
		found++
		switch i.Name {
		case "未挂载卷 · demo_buildkit-state":
			if i.Size != 250000000 || i.VolumeCreated <= 0 || i.Owner != "example" || !strings.Contains(i.Reason, "最后使用时间未知") {
				t.Fatal("evidence or usage mismatch")
			}
		case "未挂载卷 · new_registry-data", "已引用卷 · conflict":
			if i.VolumeCreated != 0 || i.Owner == "other" {
				t.Fatal("merged conflicting identities")
			}
		default:
			t.Fatal("unexpected volume")
		}
	})
	if found != 3 || requests.Load() != 2 {
		t.Fatal("expected a single metadata lookup")
	}
}
