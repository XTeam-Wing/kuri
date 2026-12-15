package engine

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kuri/internal/advice"
	"kuri/internal/engine/enginetest"
)

func TestSnapshotIdentityCompatibility(t *testing.T) {
	// Scan snapshots saved before the engine package split must continue to
	// identify the same volume and aggregate rows after a refresh.
	for key, want := range map[string]string{
		"volume:sample_buildkit-state": "f84ce264a11a8a3b1ab4e0656e668d54",
		"images-old":                   "7549c48086d3dab4b2e46d9966370faf",
	} {
		if got := itemID("/fixture/.kiri", key); got != want {
			t.Errorf("changed item ID for %s: %s", key, got)
		}
	}
}

func TestDockerItems(t *testing.T) {
	home := enginetest.Home(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.RequestURI != "/v1.44/system/df" {
			t.Errorf("unexpected request %q %q", r.Method, r.RequestURI)
		}
		fmt.Fprint(w, `{
			"LayersSize": 1000,
			"Images": [
				{"Created":1,"Size":750,"SharedSize":250,"Containers":0},
				{"Created":1,"Size":750,"SharedSize":250,"Containers":1}
			],
			"Volumes": [
				{"Name":"db","CreatedAt":"2022-04-03T01:00:00Z","UsageData":{"RefCount":0,"Size":67108864}},
				{"Name":"small","UsageData":{"RefCount":0,"Size":123}},
				{"Name":"active","UsageData":{"RefCount":1,"Size":100}},
				{"Name":"unmeasured","UsageData":{"RefCount":0,"Size":-1}},
				{"Name":"remote","UsageData":null}
			],
			"Containers":[{"State":"exited","SizeRw":33},{"State":"running","SizeRw":22}],
			"BuildCache":[{"Size":100,"Shared":true},{"Size":30,"InUse":true},{"Size":20}]
		}`)
	})
	seen := map[string]string{}
	for range 2 {
		var review, keep int64
		items := map[string]string{}
		status := Scan(t.Context(), home, func(i advice.Item) {
			if i.Group != "docker" || i.Icon != "docker" || i.Action != "reveal" ||
				i.Private != 0 || i.Path != filepath.Join(home, ".kiri") {
				t.Errorf("invalid engine entry %+v", i)
			}
			if i.ID == "" || items[i.ID] != "" || (len(seen) > 0 && seen[i.ID] != i.Name) {
				t.Fatalf("invalid or unstable ID %q", i.ID)
			}
			items[i.ID] = i.Name
			switch i.Risk {
			case "review":
				review += i.Size
			case "keep":
				keep += i.Size
			default:
				t.Errorf("unexpected risk %q", i.Risk)
			}
			if i.Size == 64<<20 && (!strings.Contains(i.Name, "db") || !strings.Contains(i.Reason, "2022-04-03")) {
				t.Errorf("missing old volume details: %+v", i)
			}
		})
		if !strings.Contains(status, "Kiri") || len(items) != 9 || review != (64<<20)+123+500+33+20 || keep != 100+500+22+30 {
			t.Fatalf("status %s, items %v, review %d, keep %d", status, items, review, keep)
		}
		seen = items
	}
}

func TestDockerWithoutEngine(t *testing.T) {
	home := enginetest.Home(t, nil)
	path := filepath.Join(home, "Library/Application Support/Kiri/vm/data.img")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 128<<20); err != nil {
		t.Fatal(err)
	}
	var items []advice.Item
	status := Scan(t.Context(), home, func(i advice.Item) { items = append(items, i) })
	if !strings.Contains(status, "未发现") || len(items) != 1 || items[0].Path != path ||
		items[0].Action != "reveal" || items[0].Risk != "keep" || items[0].Size >= 128<<20 {
		t.Fatalf("unexpected sparse file result %q %+v", status, items)
	}
}

func TestDockerRefusesRedirectsAndBrokenReports(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		code int
	}{
		{"redirect", "", http.StatusFound},
		{"partial", `{"LayersSize":0`, http.StatusOK},
		{"empty", `{}`, http.StatusOK},
		{"failure", `{"LayersSize":0}`, http.StatusInternalServerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := enginetest.Home(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1.44/system/df" {
					t.Error("followed a redirect")
				}
				w.Header().Set("Location", "/another-path")
				w.WriteHeader(test.code)
				fmt.Fprint(w, test.body)
			})
			status := Scan(t.Context(), home, func(i advice.Item) { t.Errorf("unexpected item: %+v", i) })
			if !strings.Contains(status, "无法读取") {
				t.Fatal(status)
			}
		})
	}
}

func TestDockerDeadline(t *testing.T) {
	home := enginetest.Home(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	status := Scan(ctx, home, func(advice.Item) { t.Error("unexpected item") })
	if !strings.Contains(status, "超时") {
		t.Fatal(status)
	}
}
