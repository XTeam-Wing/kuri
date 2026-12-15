package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Synthetic Trash only. Never call Finder or enumerate the user's Trash.
func fakeRecovery(t *testing.T) (*app, receipt, receipt) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, ".Trash")
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "go-build 2")
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "example.log")
	if err = os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	inode := func(p string) uint64 {
		t.Helper()
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		return info.Sys().(*syscall.Stat_t).Ino
	}
	d := receipt{ID: "dir", Name: "Go 构建缓存", Path: filepath.Join(home, goCache), Destination: dir, Inode: inode(dir), Size: 1024, Private: 256}
	f := receipt{ID: "file", Name: "工作树产物 · example.log", Path: filepath.Join(home, "tree", ".local", "example.log"), Destination: path, Inode: inode(path), Size: 512, Private: 128, Artifact: true}
	return &app{home: home, history: []receipt{d, f}}, d, f
}

func TestRecoverySnapshot(t *testing.T) {
	a, dir, file := fakeRecovery(t)
	if err := os.Mkdir(filepath.Join(a.home, ".Trash", "private-untracked"), 0700); err != nil {
		t.Fatal(err)
	}
	duplicate := file
	duplicate.ID = "duplicate"
	a.history = append(a.history, duplicate)
	got := a.recovery()
	if got.Present != 2 || got.Private != 384 || got.Other == nil || *got.Other != 1 || got.Warning != "" ||
		got.Entries[0].Category != "缓存与索引" || got.Entries[1].Category != "工作树产物" || got.Entries[2].Status == "present" {
		t.Fatalf("unexpected report: %+v", got)
	}
	data, err := json.Marshal(got)
	if err != nil || strings.Contains(string(data), "private-untracked") || strings.Contains(string(data), a.home) {
		t.Fatal("unrelated names or original paths must not be serialized")
	}
	request := request{ID: dir.ID, Confirm: "recovery"}
	if path, err := a.recoveryPath(request); err != nil || path != dir.Destination {
		t.Fatalf("wrong location: %q %v", path, err)
	}
	if err = os.Rename(dir.Destination, dir.Destination+"-old"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(dir.Destination, 0700); err != nil {
		t.Fatal(err)
	}
	a.history[1].Restored = 1
	a.history = a.history[:2]
	if _, err = a.recoveryPath(request); !errors.Is(err, errRecovery) {
		t.Fatal("replacement after preview was accepted")
	}
	got = a.recovery()
	if got.Present != 0 || got.Private != 0 || got.Entries[0].Status != "changed" || got.Entries[1].Status != "restored" {
		t.Fatalf("counted changed or restored receipts: %+v", got)
	}
}

func TestRecoveryRejectsInvalidLocations(t *testing.T) {
	a, dir, file := fakeRecovery(t)
	trash := filepath.Join(a.home, ".Trash")
	for _, req := range []request{
		{ID: dir.ID}, {ID: dir.ID, Confirm: "recovery", Path: dir.Destination},
		{ID: dir.ID, Confirm: "recovery", IDs: []string{file.ID}}, {ID: "unknown", Confirm: "recovery"},
	} {
		if _, err := a.recoveryPath(req); !errors.Is(err, errRecovery) {
			t.Fatalf("bad request accepted: %v", req)
		}
	}
	nested := filepath.Join(dir.Destination, "inner")
	if err := os.Rename(file.Destination, nested); err != nil {
		t.Fatal(err)
	}
	got := a.recovery()
	if got.Entries[1].Status != "missing" || got.Private != dir.Private || *got.Other != 0 {
		t.Fatalf("missing receipt not handled: %+v", got)
	}
	a.history[1].Destination = nested
	if a.recovery().Entries[1].Status != "unknown" {
		t.Fatal("accepted nested entry")
	}
	a.history[1] = file
	if err := os.Symlink(nested, file.Destination); err != nil {
		t.Fatal(err)
	}
	if a.recovery().Entries[1].Status != "changed" {
		t.Fatal("followed symlink")
	}
	if err := os.Rename(trash, trash+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(trash+"-old", trash); err != nil {
		t.Fatal(err)
	}
	got = a.recovery()
	if got.Warning == "" || got.Other != nil || got.Present != 0 || got.Private != 0 || got.Entries[0].Status != "unknown" {
		t.Fatalf("untrusted Trash listed: %+v", got)
	}
}

func TestRecoveryRestorationReceipt(t *testing.T) {
	a, items := trashFixture(t)
	rec := moveFixture(t, a, items[goCache])
	if got := a.recovery(); got.Present != 1 || got.Private != rec.Private {
		t.Fatalf("unexpected after move: %+v", got)
	}
	if err := a.restore(rec.ID); err != nil {
		t.Fatal(err)
	}
	got := a.recovery()
	if got.Present != 0 || got.Entries[0].Status != "restored" || got.Other == nil || *got.Other != 0 {
		t.Fatalf("unexpected after restore: %+v", got)
	}
	assertPayload(t, rec.Path, goCache)
}
