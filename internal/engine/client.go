package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const engineAPI = "http://docker/v1.44/"

// Only an existing local Unix socket is eligible. No CLI, proxy, TCP or
// DOCKER_HOST fallback may initiate or redirect an engine connection.
func localSocket(root string) string {
	socket := filepath.Join(root, "run/docker.sock")
	fi, err := os.Lstat(socket)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		return ""
	}
	real, err := filepath.EvalSymlinks(socket)
	if err != nil || real != socket {
		return ""
	}
	return socket
}

// RoundTrip does not follow redirects. For a reviewed mutation, also
// validate the exact socket before and after establishing the connection.
func roundTrip(req *http.Request, socket string, current func() bool) (*http.Response, error) {
	dialer := net.Dialer{Timeout: time.Second}
	transport := http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if current != nil && !current() {
				return nil, errVolumeChanged
			}
			conn, err := dialer.DialContext(ctx, "unix", socket)
			if err != nil {
				return nil, err
			}
			if current != nil && !current() {
				conn.Close()
				return nil, errVolumeChanged
			}
			return conn, nil
		},
	}
	return transport.RoundTrip(req)
}

func readJSON(ctx context.Context, socket, resource string, limit int64, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, engineAPI+resource, nil)
	if err != nil {
		return err
	}
	resp, err := roundTrip(req, socket, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("容器引擎返回 HTTP %d", resp.StatusCode)
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, limit))
	if err := dec.Decode(out); err != nil {
		return err
	}
	if dec.Decode(new(json.RawMessage)) != io.EOF {
		return fmt.Errorf("容器引擎统计格式不完整")
	}
	return nil
}

func readUsage(ctx context.Context, socket string) (diskUsage, error) {
	var usage diskUsage
	if err := readJSON(ctx, socket, "system/df", 32<<20, &usage); err != nil {
		return usage, err
	}
	if usage.LayersSize == nil {
		return usage, fmt.Errorf("容器引擎统计格式不完整")
	}
	return usage, nil
}
