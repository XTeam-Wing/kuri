// Package enginetest supplies disposable local Engine API fixtures for tests.
package enginetest

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// Home provides an isolated directory and an optional simulated engine.
// Keep Darwin's Unix socket path short. No fallback to the actual user's home.
func Home(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	t.Setenv("DOCKER_HOST", "tcp://invalid.invalid")
	t.Setenv("HTTP_PROXY", "http://invalid.invalid")
	// t.TempDir embeds the test name and may reuse an already allocated
	// parent, making socket paths exceed Darwin's sun_path limit.
	home, err := os.MkdirTemp("/private/tmp", "kuri-engine-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(home); err != nil {
			t.Error(err)
		}
	})
	if handler == nil {
		return home
	}
	run := filepath.Join(home, ".kiri/run")
	if err := os.MkdirAll(run, 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(run, "docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	t.Cleanup(func() { server.Close() })
	go server.Serve(listener)
	return home
}

// ComposeUsage includes a mixture of project labels and anonymous volumes.
const ComposeUsage = `{"LayersSize":0,"Volumes":[
		{"Name":"dev_registry-data","CreatedAt":"2026-05-12T09:12:51Z","Labels":{"com.docker.compose.project":"sample-project","com.docker.compose.volume":"buildkit-state","com.example.unrelated":"sensitive-test"},"UsageData":{"Size":500,"RefCount":0}},
		{"Name":"second_project_registry-data","UsageData":{"Size":100,"RefCount":0}},
		{"Name":"third-db","Labels":{"com.docker.compose.project":"other","com.docker.compose.volume":"db"},"UsageData":{"Size":50,"RefCount":3}},
		{"Name":"fourth-db","Labels":{"com.docker.compose.project":"not valid","com.docker.compose.volume":"cache"},"UsageData":{"Size":10}},
		{"Name":"unknown","UsageData":{"Size":250000000,"RefCount":0}}
	]}`
