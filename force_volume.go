package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"kuri/internal/advice"
)

var errVolumeChanged = errors.New("无法确认原卷的名称、创建时间或本机引擎，请刷新容器统计后重新核对")

// The container root is an attribution label, never an on-disk deletion
// target. The only allowed operation is DELETE on one exact engine volume.
type forceVolume struct {
	name, socket, identity string
	endpoint               os.FileInfo
}

func inspectForceVolume(ctx context.Context, home string, item advice.Item) (string, error) {
	volume, err := checkForceVolume(ctx, home, item)
	return volume.identity, err
}

func checkForceVolume(ctx context.Context, home string, item advice.Item) (forceVolume, error) {
	var empty forceVolume
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	prefix, name, ok := strings.Cut(item.Name, " · ")
	if !ok || !validVolumeName(name) || (prefix != "未挂载卷" && prefix != "已引用卷" && prefix != "引用未知卷") ||
		!filepath.IsAbs(home) || filepath.Clean(home) != home || home == "/" ||
		item.Group != "docker" || item.Icon != "docker" || item.Action != "reveal" || item.VolumeCreated <= 0 ||
		item.ID != dockerItem(item.Path, "volume:"+name, "", "", "", 0).ID {
		return empty, errVolumeChanged
	}
	var root string
	switch item.Path {
	case filepath.Join(home, "Library/Application Support/Kiri"), filepath.Join(home, ".kiri"):
		root = filepath.Join(home, ".kiri")
	case filepath.Join(home, ".docker"):
		root = filepath.Join(home, ".docker")
	default:
		return empty, errVolumeChanged
	}
	socket := dockerSocket(root)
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
		dockerVolume
		Driver, Scope string
	}
	if err := dockerRead(child, socket, "volumes/"+name, 1<<20, &v); err != nil || v.Name != name || v.Driver != "local" || v.Scope != "local" {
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
	volume := forceVolume{name: name, socket: socket, identity: fmt.Sprintf("%x", hash.Sum(nil)), endpoint: fi}
	if !volume.current() {
		return empty, errVolumeChanged
	}
	return volume, nil
}

func (v forceVolume) current() bool {
	if dockerSocket(filepath.Dir(filepath.Dir(v.socket))) != v.socket {
		return false
	}
	now, err := os.Lstat(v.socket)
	return err == nil && os.SameFile(v.endpoint, now) && now.Sys().(*syscall.Stat_t).Ctimespec == v.endpoint.Sys().(*syscall.Stat_t).Ctimespec
}

func removeForceVolume(ctx context.Context, home string, item advice.Item, identity string) error {
	if identity == "" {
		return errVolumeChanged
	}
	v, err := checkForceVolume(ctx, home, item)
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
	req, err := http.NewRequestWithContext(child, http.MethodDelete, "http://docker/v1.44/volumes/"+v.name, nil)
	if err != nil {
		return errVolumeChanged
	}
	dialer := net.Dialer{Timeout: time.Second}
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		if !v.current() {
			return nil, errVolumeChanged
		}
		conn, err := dialer.DialContext(ctx, "unix", v.socket)
		if err != nil {
			return nil, err
		}
		if !v.current() {
			conn.Close()
			return nil, errVolumeChanged
		}
		return conn, nil
	}}
	// RoundTrip makes a single request and never follows redirects.
	resp, err := transport.RoundTrip(req)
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
