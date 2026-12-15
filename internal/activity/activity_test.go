package activity

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const home = "/Users/fixture"

// Simulated -F0fn output only. Never inspect the test runner's processes.
const working = "p12\x00\nfcwd\x00n/Users/fixture/Repos/Project\x00\n"

func TestActivity(t *testing.T) {
	s := newSnapshot(home)
	s.Complete = s.descriptors(strings.NewReader(working +
		"f1\x00n/Users/fixture/Library/Caches/npm/a file\x00\n" +
		"f2\x00n/Users/fixture-other/Library/Caches/chrome/pkg\x00\n" +
		"f3\x00n\x00\n" +
		"f4\x00n127.0.0.1:80\x00\n" +
		"f5\x00n/System/Volumes/Data/Users/fixture/项目/脚本\n文件\x00\n" +
		"f6\x00n/Users/fixture/Repos/Project/src/main.go\x00\n" +
		"p13\x00\nfcwd\x00n/Users/fixture\x00\n" +
		"ftxt\x00n/Users/fixture/Repos/Other/node_modules/.bin/app\x00\n" +
		"p14\x00\nfcwd\x00n/Users/fixture/Repos/Project\x00\n"))
	if !s.Complete {
		t.Fatal("valid field stream was rejected")
	}
	for _, p := range []string{
		"/Library/Caches/npm", "/Library/Caches/NPM/a file", "/项目", "/Library/Caches/",
		"/Repos", "/Repos/Project", "/Repos/Project/node_modules",
		"/Repos/Other/node_modules", "/Repos/Other", "/Repos/Project/src",
	} {
		reason := s.Reason(home + p)
		if reason == "" || strings.Contains(reason, home) || strings.Contains(reason, "Project") {
			t.Errorf("missing or identifying activity reason for %q", p)
		}
	}
	for _, p := range []string{
		"/Library/Caches/chrome", "/Library/Caches/npm-old",
		"/Repos/Project/src/node_modules", "/Repos/Project/Nested/node_modules",
		"/Repos/Another", "/Repos/Other-2", "/Repos/Project/empty", "/node_modules",
	} {
		if s.Reason(home+p) != "" {
			t.Errorf("unrelated path %s treated as active", p)
		}
	}
	raw, err := json.Marshal(s)
	if err != nil || string(raw) != `{"Complete":true}` {
		t.Error("activity internals should not be exposed")
	}
}

func TestGoBuild(t *testing.T) {
	for exe, active := range map[string]bool{
		"/opt/homebrew/bin/go": true, "go": true,
		"/usr/local/go/pkg/tool/darwin_arm64/compile": true,
		"/usr/local/go/pkg/tool/darwin_arm64/link":    true,
		"/usr/bin/link": false, "gopls": false, "gofmt": false, "/Applications/Go IDE.app/bin/ide": false,
	} {
		s := newSnapshot(home)
		s.Complete = s.executables(strings.NewReader("/bin/sh\n" + exe + "\n"))
		if !s.Complete || (s.Reason(home+"/Library/Caches/go-build") != "") != active {
			t.Errorf("incorrect activity detection for %s", exe)
		}
		if s.Reason(home+"/Library/Caches/go-build-archive") != "" {
			t.Error("incorrect sibling match")
		}
	}
}

func TestTempAliases(t *testing.T) {
	s := newSnapshot(home)
	s.extra = []string{"/private/tmp", "/private/var/folders/xy/demo/t"}
	s.Complete = true
	s.track("/tmp/a/cache", false)
	s.track("/System/Volumes/Data/private/var/folders/xy/demo/T/launch/work", true)
	if s.Reason("/private/tmp/a") == "" || s.Reason("/var/folders/xy/demo/T/launch") == "" || s.Reason("/tmp/another") != "" {
		t.Fatal("temporary root boundaries are inconsistent")
	}
}

func TestIncomplete(t *testing.T) {
	for _, stream := range []string{
		"", "p1\x00\nf2\x00n/usr/local/bin/test\x00\n", "pBAD\x00\n", "fcwd\x00n/tmp\x00\n",
		working + "f2\x00n/truncated", working + "f3\x00", working + "n/tmp\x00",
	} {
		s := newSnapshot(home)
		if s.descriptors(strings.NewReader(stream)) {
			t.Error("accepted incomplete lsof data")
		}
	}
	if newSnapshot(home).executables(strings.NewReader("  \n")) {
		t.Error("empty executable stream")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := Load(ctx, home)
	if s.Complete || s.Reason(home+"/cache") == "" || (*Snapshot)(nil).Reason(home+"/cache") == "" {
		t.Error("an incomplete snapshot must not authorize bulk selection")
	}
}
