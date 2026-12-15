//go:build darwin

package removal

import (
	"context"
	"crypto/sha256"
	"path/filepath"

	"kuri/internal/advice"
	"kuri/internal/tempfiles"
)

// Target binds an automatic candidate to the observed inode and the policy
// for that kind of source. There is no switch to enable force mode.
type Target struct {
	path                          string
	device                        int32
	inode                         uint64
	dir, sharedTemp               bool
	cache, goBuild, chrome, trivy bool
}

// Cache applies stricter checks for well-known compiler and browser layouts.
func Cache(home string, i advice.Item) Target {
	chromeRoot := filepath.Join(home, "Library/Application Support/Google/Chrome")
	return Target{
		path: i.Path, device: i.Device, inode: i.Inode, dir: true, cache: true,
		goBuild: i.Path == filepath.Join(home, "Library/Caches/go-build"),
		chrome:  i.Group == "cache" && (i.Path == filepath.Join(chromeRoot, "GraphiteDawnCache") || i.Path == filepath.Join(chromeRoot, "Default/DawnWebGPUCache")),
		trivy:   i.Path == filepath.Join(home, "Library/Caches/trivy/db"),
	}
}

// Artifact is a single ignored file in a linked checkout, never its parent.
func Artifact(tree advice.Item, file advice.Artifact) Target {
	if !filepath.IsLocal(file.Relative) || filepath.Clean(file.Relative) != file.Relative {
		return Target{}
	}
	return Target{path: filepath.Join(tree.Path, file.Relative), device: file.Device, inode: file.Inode,
		trivy: file.Kind == "工具缓存" && filepath.Base(file.Relative) == "trivy.db"}
}

// Temporary uses the temporary scanner's recorded kind and identity.
func Temporary(t tempfiles.Entry) Target {
	return Target{path: t.Path, device: t.Device, inode: t.Inode, dir: t.Dir, sharedTemp: true}
}

// Preview shares one mount snapshot across the read-only pass. Removal
// always obtains fresh mount information, even in the same batch.
type Preview struct{ mounts []string }

// NewPreview takes a read-only snapshot for use during plan preparation.
func NewPreview() (*Preview, error) {
	mounts, err := readMounts()
	if err != nil {
		return nil, err
	}
	return &Preview{mounts: mounts}, nil
}

func (t Target) walker(ctx context.Context, record bool) walker {
	return walker{Target: t, ctx: ctx, hash: sha256.New(), remaining: 1_000_000, record: record}
}

// Fingerprint binds all reviewed children without retaining any file data.
func (p *Preview) Fingerprint(ctx context.Context, t Target) ([32]byte, error) {
	w := t.walker(ctx, false)
	return w.inspect(p.mounts, nil, nil)
}

// Remove verifies the fingerprint and calls check immediately before
// unlinking. The caller must recheck source eligibility and cancellation.
func (t Target) Remove(ctx context.Context, expected [32]byte, check func() error) error {
	if check == nil {
		return ErrChanged
	}
	mounts, err := readMounts()
	if err != nil {
		return err
	}
	w := t.walker(ctx, true)
	_, err = w.inspect(mounts, &expected, check)
	return err
}
