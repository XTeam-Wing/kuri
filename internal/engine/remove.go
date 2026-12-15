package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"kuri/internal/advice"
)

var errVolumeChanged = errors.New("无法确认原卷的名称、创建时间或本机引擎，请刷新容器统计后重新核对")

// The container root is an attribution label, never an on-disk deletion
// target. The only allowed operation is DELETE on one exact engine volume.
type verifiedVolume struct {
	name, socket, identity string
	endpoint               os.FileInfo
}

// InspectVolume returns a local identity for an explicit single-volume review.
// Missing creation time or a nonlocal engine invalidates the selection.
func InspectVolume(ctx context.Context, home string, item advice.Item) (string, error) {
	volume, err := inspectVolume(ctx, home, item)
	return volume.identity, err
}

func inspectVolume(ctx context.Context, home string, item advice.Item) (verifiedVolume, error) {
	var empty verifiedVolume
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	name, root, err := volumeTarget(home, item)
	if err != nil || name == "" || !filepath.IsAbs(home) || filepath.Clean(home) != home || home == "/" ||
		item.Icon != "docker" || item.Action != "reveal" || item.VolumeCreated <= 0 {
		return empty, errVolumeChanged
	}
	socket := localSocket(root)
	if socket == "" {
		return empty, errVolumeChanged
	}
	fi, err := os.Lstat(socket)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return empty, errVolumeChanged
	}
	st := fi.Sys().(*syscall.Stat_t)
	if st.Uid != uint32(os.Getuid()) || st.Ino == 0 {
		return empty, errVolumeChanged
	}
	child, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var v struct {
		volume
		Driver, Scope string
	}
	if err := readJSON(child, socket, "volumes/"+name, 1<<20, &v); err != nil || v.Name != name || v.Driver != "local" || v.Scope != "local" {
		return empty, errVolumeChanged
	}
	created, err := time.Parse(time.RFC3339Nano, v.CreatedAt)
	if err != nil || created.Unix() != item.VolumeCreated || created.After(time.Now()) {
		return empty, errVolumeChanged
	}
	// Bind full subsecond creation time and socket identity, not mutable usage
	// metrics. No raw engine response or local mountpoint leaves this method.
	hash := sha256.New()
	fmt.Fprintf(hash, "%s\x00%s\x00%d:%d:%d\x00%s\x00%s\x00%s", item.ID, socket, st.Dev, st.Ino, st.Ctimespec.Nano(), created.UTC().Format(time.RFC3339Nano), v.project(), v.logical())
	volume := verifiedVolume{name: name, socket: socket, identity: fmt.Sprintf("%x", hash.Sum(nil)), endpoint: fi}
	if !volume.current() {
		return empty, errVolumeChanged
	}
	return volume, nil
}

func (v verifiedVolume) current() bool {
	if localSocket(filepath.Dir(filepath.Dir(v.socket))) != v.socket {
		return false
	}
	now, err := os.Lstat(v.socket)
	return err == nil && os.SameFile(v.endpoint, now) && now.Sys().(*syscall.Stat_t).Ctimespec == v.endpoint.Sys().(*syscall.Stat_t).Ctimespec
}

// RemoveVolume verifies the reviewed identity again, then asks only that
// engine to delete the exact volume. In-use volumes stay with their containers.
func RemoveVolume(ctx context.Context, home string, item advice.Item, identity string) error {
	if identity == "" {
		return errVolumeChanged
	}
	v, err := inspectVolume(ctx, home, item)
	if err != nil {
		return err
	}
	if v.identity != identity {
		return errVolumeChanged
	}
	// Never pass force=true, use a prune endpoint or stop a container. The
	// engine checks for active references at the moment of removal.
	child, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(child, http.MethodDelete, engineAPI+"volumes/"+v.name, nil)
	if err != nil {
		return errVolumeChanged
	}
	resp, err := roundTrip(req, v.socket, v.current)
	if err != nil {
		return errors.New("未能确认容器卷移除结果，请刷新容器统计核对")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusConflict:
		return errors.New("容器引擎拒绝移除，卷仍被引用。栗子不会停止或移除容器。")
	case http.StatusNotFound:
		return errVolumeChanged
	default:
		return fmt.Errorf("未能确认容器卷移除结果，容器引擎返回 HTTP %d", resp.StatusCode)
	}
}
