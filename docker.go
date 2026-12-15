package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"kuri/internal/advice"
	"kuri/internal/scan"
)

func (instance *app) dockerRefresh(ctx context.Context) error {
	if !instance.dockerLock.TryLock() {
		return fmt.Errorf("正在读取容器引擎")
	}
	defer instance.dockerLock.Unlock()
	instance.mu.Lock()
	generation := instance.generation
	blocked := instance.last.Scanning || instance.busy
	instance.mu.Unlock()
	if blocked {
		return fmt.Errorf("请等待当前任务完成")
	}
	items := []advice.Item{}
	status := dockerItems(ctx, instance.home, func(item advice.Item) { items = append(items, item) })
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if generation != instance.generation || instance.busy || ctx.Err() != nil {
		return fmt.Errorf("扫描已更新")
	}
	if strings.HasPrefix(status, "无法读取") || strings.HasSuffix(status, "超时") {
		instance.last.Docker = status + "，保留上次统计。"
		instance.dockerAt = time.Time{}
		return nil
	}
	for n, row := range items {
		item := annotate(row, nil, time.Now())
		if prev, ok := instance.items[item.ID]; ok && cloudMatches(prev, item) {
			item.AI, item.Provider, item.Method, item.AICache = prev.AI, prev.Provider, prev.Method, prev.AICache
		}
		items[n] = item
	}
	for id, item := range instance.items {
		if item.Group == "docker" {
			delete(instance.items, id)
		}
	}
	for _, item := range items {
		instance.items[item.ID] = item
	}
	instance.dockerAt = time.Now()
	instance.last.Docker = status
	instance.saveScan()
	return nil
}

// Only the two Compose attribution labels are decoded for volumes. Never
// collect mount locations, arbitrary labels, container names or commands.
type dockerUsage struct {
	LayersSize *int64
	Images     []struct {
		Size, Created          int64
		SharedSize, Containers *int64
	}
	Containers []struct {
		State  string
		SizeRw int64
	}
	Volumes    []dockerVolume
	BuildCache []struct {
		Size          int64
		InUse, Shared bool
	}
}

func dockerItem(path, key, name, risk, reason string, size int64) advice.Item {
	id := sha256.Sum256([]byte("docker\x00" + path + "\x00" + key))
	return advice.Item{
		ID: fmt.Sprintf("%x", id[:16]), Group: "docker", Icon: "docker", Action: "reveal",
		Path: path, Name: name, Risk: risk, Reason: reason, Size: size,
	}
}

// Kiri's sparse file is the host observation. Engine figures below describe
// its contents and must never be added to its allocated size.
func dockerItems(ctx context.Context, home string, emit func(advice.Item)) string {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	kiri := filepath.Join(home, "Library/Application Support/Kiri")
	image := filepath.Join(kiri, "vm/data.img")
	if fi, err := os.Lstat(image); err == nil && fi.Mode().IsRegular() {
		if e, err := scan.Tree(ctx, image, 0); err == nil && !e.Dir {
			item := dockerItem(image, "disk", "Kiri 虚拟磁盘 · 宿主", "keep",
				"显示宿主已分配空间。磁盘包含镜像、容器和持久卷，请勿移除 data.img。", e.Size)
			item.Modified, item.Private, item.Unknown = e.Modified, e.Private, e.Unknown
			emit(item)
		}
	}
	status := "未发现运行中的本地容器引擎"
	for _, dir := range []string{".kiri", ".docker"} {
		if ctx.Err() != nil {
			break
		}
		root := filepath.Join(home, dir)
		socket := dockerSocket(root)
		if socket == "" {
			continue
		}
		started := time.Now()
		usage, err := dockerDF(ctx, socket)
		if err != nil {
			status = "无法读取本地引擎的空间统计"
			continue
		}
		usage.fillVolumeMetadata(ctx, socket, started)
		engine := "Docker"
		if dir == ".kiri" {
			engine = "Kiri"
			if fi, err := os.Lstat(kiri); err == nil && fi.IsDir() {
				root = kiri
			}
		}
		usage.publish(root, time.Now(), emit)
		return fmt.Sprintf("%s · %d 个卷，%d 个镜像，%d 个容器。引擎用量不与宿主相加", engine,
			len(usage.Volumes), len(usage.Images), len(usage.Containers))
	}
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return "读取本地容器引擎超时"
	case context.Canceled:
		return "已停止读取本地容器引擎"
	}
	return status
}

// Pin the disk-usage schema. Never consult DOCKER_HOST, TCP, HTTP proxies or
// redirects, and never run the CLI (some wrappers start the VM on demand).
func dockerSocket(root string) string {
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

func dockerRead(ctx context.Context, socket, resource string, limit int64, out any) error {
	dialer := net.Dialer{Timeout: time.Second}
	client := &http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socket)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/v1.44/"+resource, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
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

func dockerDF(ctx context.Context, socket string) (dockerUsage, error) {
	var usage dockerUsage
	if err := dockerRead(ctx, socket, "system/df", 32<<20, &usage); err != nil {
		return usage, err
	}
	if usage.LayersSize == nil {
		return usage, fmt.Errorf("容器引擎统计格式不完整")
	}
	return usage, nil
}

func (d dockerUsage) publish(path string, now time.Time, emit func(advice.Item)) {
	add := func(key, name, risk, reason string, size int64) {
		if size > 0 {
			emit(dockerItem(path, key, name, risk, reason, size))
		}
	}
	cutoff := now.AddDate(0, 0, -30)
	// A zero reference count is not permission to remove persistent data.
	sort.Slice(d.Volumes, func(i, j int) bool {
		a, b := d.Volumes[i], d.Volumes[j]
		if a.UsageData == nil || b.UsageData == nil {
			return a.UsageData != nil
		}
		if a.UsageData.Size == b.UsageData.Size {
			return a.Name < b.Name
		}
		return a.UsageData.Size > b.UsageData.Size
	})
	var unused, retained int64
	var listed, other int
	for _, v := range d.Volumes {
		u := v.UsageData
		if u == nil || u.Size <= 0 {
			continue
		}
		free := u.RefCount != nil && *u.RefCount == 0
		created, err := time.Parse(time.RFC3339, v.CreatedAt)
		old := err == nil && created.Before(cutoff)
		large := u.Size >= 128<<20 || old && u.Size >= 16<<20
		// Large anonymous IDs remain grouped after the first five. Keep
		// project volumes attributable even after a newer volume appears.
		identified := v.project() != "" || v.logical() != "" || v.kind() != ""
		if validVolumeName(v.Name) && (identified || large && (listed < 5 || !anonymousVolume.MatchString(v.Name))) {
			ref := "引擎未报告容器引用数。"
			prefix, risk := "引用未知卷 · ", "keep"
			if free {
				ref = "上次统计时容器引用数为 0。"
				prefix, risk = "未挂载卷 · ", "review"
			} else if u.RefCount != nil && *u.RefCount > 0 {
				ref = fmt.Sprintf("上次统计时有 %d 个容器引用。", *u.RefCount)
				prefix = "已引用卷 · "
			}
			i := dockerItem(path, "volume:"+v.Name, prefix+v.Name, risk, "", u.Size)
			emit(v.describe(i, ref))
			if free {
				listed++
			}
		} else if free {
			unused += u.Size
			other++
		} else {
			retained += u.Size
		}
	}
	add("volumes-free", fmt.Sprintf("其他未挂载卷 · %d 个", other), "review",
		"引用数为零的卷可能仍有持久数据，需逐个确认，禁止批量清理。", unused)
	add("volumes-retained", "已引用或状态未知的卷", "keep", "可能包含正在使用的数据，请保留。", retained)

	// Shared layers belong to the engine-wide total exactly once.
	var oldBytes, stopped, live, cache, busy int64
	var oldCount int
	for _, image := range d.Images {
		if image.Created > 0 && image.Created < cutoff.Unix() && image.Containers != nil && *image.Containers == 0 &&
			image.SharedSize != nil && *image.SharedSize >= 0 && image.Size > *image.SharedSize {
			oldBytes += image.Size - *image.SharedSize
			oldCount++
		}
	}
	add("images-old", fmt.Sprintf("未引用的旧镜像 · %d 个", oldCount), "review",
		"创建超过 30 天，仅计独占层。创建时间不代表最后使用时间，请核实能否重新获取。", oldBytes)
	add("images-rest", "其余镜像层", "keep", "含共享层、近期及已引用的镜像。", *d.LayersSize-oldBytes)
	for _, container := range d.Containers {
		if container.State == "exited" || container.State == "dead" {
			stopped += max(0, container.SizeRw)
		} else {
			live += max(0, container.SizeRw)
		}
	}
	add("stopped", "已停止容器的写入层", "review", "可能包含未导出的变更，不含镜像和挂载卷。", stopped)
	add("active", "其他容器的写入层", "keep", "可能仍在运行或暂停中，请保留。", live)
	for _, c := range d.BuildCache {
		if c.Shared {
			continue // Already included in image layers.
		}
		if c.InUse {
			busy += max(0, c.Size)
		} else {
			cache += max(0, c.Size)
		}
	}
	add("cache", "空闲构建缓存", "review", "仅计未共享且未占用的缓存。重建可能需要下载依赖。", cache)
	add("cache-in-use", "在用构建缓存", "keep", "构建任务正在引用，请保留。", busy)
}
