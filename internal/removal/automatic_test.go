//go:build darwin

package removal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"kuri/internal/advice"
	"kuri/internal/tempfiles"
)

func cacheFixture(t *testing.T) (string, advice.Item) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "Library/Caches/go-build")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "payload"), []byte("test fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat := fi.Sys().(*syscall.Stat_t)
	return home, advice.Item{Group: "cache", Path: path, Device: stat.Dev, Inode: stat.Ino}
}

func TestAutoDeletePreflightBoundaries(t *testing.T) {
	home, item := cacheFixture(t)
	target := Cache(home, item)
	for _, mount := range []string{home, item.Path, filepath.Join(item.Path, "nested")} {
		if _, err := (&Preview{mounts: []string{strings.ToLower(mount)}}).Fingerprint(t.Context(), target); err == nil {
			t.Fatalf("mount accepted: %s", mount)
		}
	}
	if !clearOfMounts(item.Path, []string{strings.ToLower(item.Path) + "-other"}) {
		t.Fatal("sibling mount rejected")
	}
	info, err := os.Lstat(filepath.Join(item.Path, "payload"))
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	for _, change := range []func(*syscall.Stat_t){
		func(s *syscall.Stat_t) { s.Uid++ }, func(s *syscall.Stat_t) { s.Nlink++ },
		func(s *syscall.Stat_t) { s.Flags |= 0x8000 }, func(s *syscall.Stat_t) { s.Flags |= 0x40000000 },
		func(s *syscall.Stat_t) { s.Dev++ },
	} {
		orig := *stat
		change(stat)
		if _, err := readMetadata(info, item.Device, false); err == nil {
			t.Fatal("untrusted identity accepted")
		}
		*stat = orig
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (&Preview{}).Fingerprint(ctx, target); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled walk continued")
	}
	if _, err := os.Lstat(item.Path); err != nil {
		t.Fatal("directory changed during preview")
	}
}

func TestAutoDeleteRechecksAfterFinalWalk(t *testing.T) {
	for _, mode := range []string{"cancel", "write"} {
		t.Run(mode, func(t *testing.T) {
			home, item := cacheFixture(t)
			target := Cache(home, item)
			preview, err := NewPreview()
			if err != nil {
				t.Fatal(err)
			}
			stamp, err := preview.Fingerprint(t.Context(), target)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			expected := ErrChanged
			payload := filepath.Join(item.Path, "payload")
			want, err := os.ReadFile(payload)
			if err != nil {
				t.Fatal(err)
			}
			checked := false
			err = target.Remove(ctx, stamp, func() error {
				checked = true
				if mode == "cancel" {
					expected = context.Canceled
					cancel()
					return ctx.Err()
				}
				// A read handle is allowed, but a write after the final walk is a change.
				want = []byte("changed after final walk")
				return os.WriteFile(payload, want, 0600)
			})
			if !checked || !errors.Is(err, expected) {
				t.Fatalf("final check ignored: %v", err)
			}
			got, err := os.ReadFile(payload)
			if err != nil || string(got) != string(want) {
				t.Fatal("changed payload lost")
			}
		})
	}
}

// Both automatic and explicitly forced deletions use this final, ordered
// walk. Changes to later entries must stop it and report partial deletion.
func TestAutoDeletePartialOnLateChange(t *testing.T) {
	home, item := cacheFixture(t)
	later := filepath.Join(item.Path, "second.bin")
	if err := os.WriteFile(later, []byte("initial"), 0600); err != nil {
		t.Fatal(err)
	}
	target := Cache(home, item)
	preview, err := NewPreview()
	if err != nil {
		t.Fatal(err)
	}
	stamp, err := preview.Fingerprint(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	err = target.Remove(t.Context(), stamp, func() error {
		return os.WriteFile(later, []byte("modified during cleanup"), 0600)
	})
	if !errors.Is(err, ErrPartial) {
		t.Fatalf("missing partial removal result: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(item.Path, "payload")); !os.IsNotExist(err) {
		t.Fatal("expected first file to be removed")
	}
	if got, err := os.ReadFile(later); err != nil || string(got) != "modified during cleanup" {
		t.Fatal("changed file lost")
	}
}

func TestAutomaticTargetScope(t *testing.T) {
	home, item := cacheFixture(t)
	preview, err := NewPreview()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(item.Path, "payload")
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	file := advice.Artifact{Relative: "../payload", Device: st.Dev, Inode: st.Ino}
	if _, err := preview.Fingerprint(t.Context(), Artifact(item, file)); !errors.Is(err, ErrChanged) {
		t.Fatal("escaped checkout accepted")
	}
	temp := tempfiles.Entry{Path: path, Device: st.Dev, Inode: st.Ino, Dir: true}
	if _, err := preview.Fingerprint(t.Context(), Temporary(temp)); !errors.Is(err, ErrChanged) {
		t.Fatal("file accepted as directory")
	}
	temp.Dir = false
	target := Temporary(temp)
	stamp, err := preview.Fingerprint(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	if err := target.Remove(t.Context(), stamp, nil); !errors.Is(err, ErrChanged) {
		t.Fatal("missing source check accepted")
	}
	if err := target.Remove(t.Context(), stamp, func() error { return context.Canceled }); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored source veto")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("source removed after rejection")
	}
	if err := target.Remove(t.Context(), stamp, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("selected entry still present")
	}
	if _, err := os.Stat(filepath.Join(home, "Library/Caches/go-build")); err != nil {
		t.Fatal("parent directory removed")
	}
}
