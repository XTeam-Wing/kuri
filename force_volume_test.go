package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kuri/internal/advice"
)

const testVolumeJSON = `{"Name":"demo_buildkit-state","Driver":"local","Scope":"local","CreatedAt":"2025-03-01T12:00:00.010Z","Labels":{"com.docker.compose.project":"demo","other":"unrelated metadata"}}`

func testVolumeItem(root string) advice.Item {
	v := dockerVolume{Name: "demo_buildkit-state", CreatedAt: "2025-03-01T12:00:00.010Z"}
	v.Labels.Project = "demo"
	return v.describe(dockerItem(root, "volume:"+v.Name, "未挂载卷 · "+v.Name, "review", "", 500), "")
}

func TestForceVolumeSingleEngineRequest(t *testing.T) {
	for _, mode := range []string{"docker", "kiri", "kiri app", "in use", "redirect", "missing", "unexpected"} {
		t.Run(mode, func(t *testing.T) {
			var inspections, requests atomic.Int32
			home := dockerFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.RequestURI != "/v1.44/volumes/demo_buildkit-state" || r.Header.Get("Authorization") != "" {
					t.Errorf("unexpected endpoint %s", r.RequestURI)
					w.WriteHeader(400)
					return
				}
				switch r.Method {
				case "GET":
					inspections.Add(1)
					fmt.Fprint(w, testVolumeJSON)
				case "DELETE":
					requests.Add(1)
					switch mode {
					case "in use":
						w.WriteHeader(409)
						fmt.Fprint(w, "private data")
					case "redirect":
						w.Header().Set("Location", "/unguarded")
						w.WriteHeader(307)
					case "missing":
						w.WriteHeader(404)
					case "unexpected":
						w.WriteHeader(200)
					default:
						w.WriteHeader(http.StatusNoContent)
					}
				default:
					t.Error("unexpected method")
				}
			})
			root := filepath.Join(home, ".kiri")
			if mode == "docker" {
				if err := os.Rename(root, filepath.Join(home, ".docker")); err != nil {
					t.Fatal(err)
				}
				root = filepath.Join(home, ".docker")
			} else if mode == "kiri app" {
				root = filepath.Join(home, "Library/Application Support/Kiri")
				if err := os.MkdirAll(root, 0700); err != nil {
					t.Fatal(err)
				}
			}
			sentinel := filepath.Join(root, "host-file")
			if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			item := testVolumeItem(root)
			key, err := inspectForceVolume(t.Context(), home, item)
			if err != nil || len(key) != 64 || requests.Load() != 0 || inspections.Load() != 1 {
				t.Fatalf("preview: %v", err)
			}
			err = removeForceVolume(t.Context(), home, item, key)
			switch mode {
			case "docker", "kiri", "kiri app":
				if err != nil {
					t.Fatal(err)
				}
			case "in use":
				if err == nil || !strings.Contains(err.Error(), "引用") || strings.Contains(err.Error(), "private") {
					t.Fatal("invalid reference error")
				}
			default:
				if err == nil {
					t.Fatal("unconfirmed response accepted")
				}
			}
			if requests.Load() != 1 || inspections.Load() != 2 {
				t.Fatal("wrong request count")
			}
			if b, e := os.ReadFile(sentinel); e != nil || string(b) != "keep" {
				t.Fatal("host file affected")
			}
		})
	}
}

func TestForceVolumeRejectChangedAndUnknown(t *testing.T) {
	var response atomic.Value
	response.Store(testVolumeJSON)
	var requests atomic.Int32
	home := dockerFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.RequestURI != "/v1.44/volumes/demo_buildkit-state" {
			t.Error("tried to mutate or inspect an invalid target")
			w.WriteHeader(400)
			return
		}
		requests.Add(1)
		fmt.Fprint(w, response.Load().(string))
	})
	item := testVolumeItem(filepath.Join(home, ".kiri"))
	key, err := inspectForceVolume(t.Context(), home, item)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []advice.Item{
		dockerItem(item.Path, "volumes-free", "其他未挂载卷 · 1 个", "review", "", 500),
		dockerItem(item.Path, "images-old", "未挂载卷 · demo_buildkit-state", "review", "", 500),
		dockerItem(item.Path, "volume:../data", "未挂载卷 · ../data", "review", "", 500),
		testVolumeItem(filepath.Join(home, "Library/Application Support/Kiri/vm/data.img")),
		testVolumeItem(filepath.Join(home, ".docker")),
		testVolumeItem(home),
	} {
		bad.VolumeCreated = item.VolumeCreated
		if removeForceVolume(t.Context(), home, bad, key) == nil {
			t.Fatal("non-volume or alternate engine accepted")
		}
	}
	missing := item
	missing.VolumeCreated = 0
	if removeForceVolume(t.Context(), home, missing, key) == nil || removeForceVolume(t.Context(), home, item, "") == nil {
		t.Fatal("unbound identity")
	}
	if requests.Load() != 1 {
		t.Fatal("unnecessary inspections")
	}
	for _, bad := range []string{
		strings.Replace(testVolumeJSON, ".010Z", ".011Z", 1), strings.Replace(testVolumeJSON, "demo_buildkit-state", "other", 1),
		strings.Replace(testVolumeJSON, "2025-", "2024-", 1), strings.Replace(testVolumeJSON, "local", "remote", 1),
		strings.Replace(testVolumeJSON, `"demo"`, `"new-owner"`, 1),
		testVolumeJSON + testVolumeJSON, `{}`,
	} {
		response.Store(bad)
		if removeForceVolume(t.Context(), home, item, key) == nil {
			t.Fatal("changed volume accepted")
		}
	}
	response.Store(testVolumeJSON)
	if removeForceVolume(t.Context(), home, item, "fake") == nil {
		t.Fatal("invalid ticket")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := removeForceVolume(ctx, home, item, key); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	sock := filepath.Join(home, ".kiri/run/docker.sock")
	if err := os.Rename(sock, sock+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sock+".old", sock); err != nil {
		t.Fatal(err)
	}
	if removeForceVolume(t.Context(), home, item, key) == nil {
		t.Fatal("socket alias accepted")
	}
}

func TestForceSmallProjectVolumeMetadata(t *testing.T) {
	home := dockerFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("write")
		}
		switch r.URL.Path {
		case "/v1.44/system/df":
			fmt.Fprint(w, `{"LayersSize":0,"Volumes":[{"Name":"demo_cache","UsageData":{"Size":512,"RefCount":0}}]}`)
		case "/v1.44/volumes":
			fmt.Fprint(w, `{"Volumes":[{"Name":"demo_cache","CreatedAt":"2025-03-01T12:00:00.010Z","Labels":{"com.docker.compose.project":"demo"}}]}`)
		default:
			t.Error("unexpected API")
		}
	})
	var target advice.Item
	dockerItems(t.Context(), home, func(i advice.Item) { target = i })
	if target.Name != "未挂载卷 · demo_cache" || target.Size != 512 || target.VolumeCreated != time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC).Unix() {
		t.Fatalf("small project volume metadata unavailable: %+v", target)
	}
}
