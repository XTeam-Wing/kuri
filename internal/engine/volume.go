package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"kuri/internal/advice"
)

type volume struct {
	Name, CreatedAt string
	Labels          struct {
		Project string `json:"com.docker.compose.project"`
		Volume  string `json:"com.docker.compose.volume"`
	}
	UsageData *struct {
		RefCount *int
		Size     int64
	}
}

var (
	volumeIdentifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,254}$`)
	anonymousVolume  = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
)

func validVolumeName(name string) bool { return volumeIdentifier.MatchString(name) }

func (v volume) project() string {
	if validVolumeName(v.Labels.Project) {
		return v.Labels.Project
	}
	return ""
}

func (v volume) logical() string {
	if validVolumeName(v.Labels.Volume) {
		return v.Labels.Volume
	}
	return ""
}

// Prefer Compose's logical name over any custom physical name. A name is
// evidence of intent only. It never establishes the volume's contents.
func (v volume) kind() string {
	name := v.logical()
	if name == "" {
		name = v.Name
	}
	n := strings.ToLower(strings.ReplaceAll(name, "_", "-"))
	switch {
	case n == "buildkit-state" || strings.HasSuffix(n, "-buildkit-state") ||
		strings.HasPrefix(n, "buildx-buildkit-") && strings.HasSuffix(n, "-state"):
		return "buildkit"
	case n == "registry-data" || strings.HasSuffix(n, "-registry-data"):
		return "registry"
	}
	return ""
}

const (
	buildVolume    = "可能用于 BuildKit 构建状态、缓存和中间层"
	registryVolume = "可能用于本地镜像仓库的镜像层与清单"
	genericVolume  = "容器持久化数据卷，具体内容待确认"
)

// VolumePurpose returns an anonymous label, or an empty string for non-volume rows.
// Only fixed vocabulary crosses the cloud boundary. In particular, neither
// Compose label nor a physical name is ever used as an outbound prompt.
func VolumePurpose(item advice.Item) string {
	switch item.Purpose {
	case buildVolume:
		return "容器构建中间数据卷"
	case registryVolume:
		return "容器镜像仓库数据卷"
	case genericVolume:
		return "容器持久化数据卷"
	}
	return ""
}

func (v volume) describe(item advice.Item, ref string) advice.Item {
	item.Owner = v.project()
	item.Source = "本机容器引擎"
	if item.Owner != "" {
		item.Source += " · Compose 项目标签"
	} else if !strings.HasPrefix(v.Name, "buildx_buildkit_") {
		// Only infer a prefix when the suffix is a known logical volume.
		logical := v.logical()
		if logical == "" && v.kind() != "" {
			for _, suffix := range []string{"buildkit-state", "registry-data", "buildkit_state", "registry_data"} {
				if strings.HasSuffix(v.Name, "_"+suffix) {
					logical = suffix
					break
				}
			}
		}
		if owner, ok := strings.CutSuffix(v.Name, "_"+logical); logical != "" && ok && validVolumeName(owner) {
			item.Owner = owner + "（推测）"
			item.Source += " · 无项目标签，按卷名前缀推测"
		}
	}
	if item.Owner == "" {
		item.Source += " · 无可核实的项目归属"
	}
	if logical := v.logical(); logical != "" {
		item.Source += " · Compose 逻辑卷 " + logical
	} else if v.kind() != "" {
		item.Source += " · 按卷名推测用途"
	}
	switch v.kind() {
	case "buildkit":
		item.Purpose = buildVolume
		item.Impact = "可能丢失尚未导出的构建成果，后续构建也可能需要重新下载和编译。先核对构建器、镜像导出和备份。"
	case "registry":
		item.Purpose = registryVolume
		item.Impact = "未推送到其他仓库的镜像可能只有这一份。先核实镜像清单、上游副本和备份。"
	default:
		item.Purpose = genericVolume
		item.Impact = "可能保存数据库或其他唯一副本。先核实用途、所属项目和可恢复的备份。"
	}
	item.Reason = ref
	if created, err := time.Parse(time.RFC3339, v.CreatedAt); err == nil {
		item.VolumeCreated = created.Unix()
		item.Reason += "创建于 " + created.Local().Format("2006-01-02 15:04") + "，最后使用时间未知。"
	} else {
		item.Reason += "创建和最后使用时间均未知。"
	}
	item.Reason += "未读取卷内文件。无容器引用也不能证明数据可以丢弃。"
	return item
}

func (v volume) checkReferences(ctx context.Context, socket string) string {
	if u := v.UsageData; u != nil && u.RefCount != nil && *u.RefCount >= 0 {
		return fmt.Sprintf("本次核对有 %d 个容器引用。", *u.RefCount)
	}
	// Docker volume inspect normally omits UsageData. Ask the engine whether
	// this exact name is unused, without reading the full disk usage report
	// or enumerating containers, their commands or their mount paths.
	// A missing match alone is inconclusive. Require a positive match even
	// when reporting use, since the volume could have been replaced.
	for _, dangling := range []string{"true", "false"} {
		filters, _ := json.Marshal(map[string][]string{"name": {v.Name}, "dangling": {dangling}})
		var result struct {
			Volumes []struct{ Name, CreatedAt string }
		}
		if readJSON(ctx, socket, "volumes?filters="+url.QueryEscape(string(filters)), 1<<20, &result) != nil {
			break
		}
		for _, match := range result.Volumes {
			if match.Name == v.Name && (match.CreatedAt == "" || match.CreatedAt == v.CreatedAt) {
				if dangling == "false" {
					return "本次核对仍有容器引用，具体数量未知，请保留。"
				}
				return "本次核对容器引用数为 0。"
			}
		}
	}
	return "本次无法确认零引用，卷可能已被引用或已变化，请刷新容器统计。"
}

// Both analysis and removal must resolve the same scan-issued ID to the
// same engine. Aggregated counters have no volume name or target directory.
func volumeTarget(home string, item advice.Item) (name, root string, err error) {
	prefix, name, found := strings.Cut(item.Name, " · ")
	if !found || (prefix != "未挂载卷" && prefix != "已引用卷" && prefix != "引用未知卷") {
		return "", "", nil
	}
	if item.Group != "docker" || !validVolumeName(name) || item.ID != itemID(item.Path, "volume:"+name) {
		return "", "", errors.New("无法核对卷身份。")
	}
	switch item.Path {
	case filepath.Join(home, "Library/Application Support/Kiri"), filepath.Join(home, ".kiri"):
		return name, filepath.Join(home, ".kiri"), nil
	case filepath.Join(home, ".docker"):
		return name, filepath.Join(home, ".docker"), nil
	default:
		return "", "", errors.New("无法核对引擎来源。")
	}
}

// Evidence refreshes the available metadata for one container resource.
// Only named volumes have a cheap per-item metadata endpoint. For other
// aggregates, the full inventory belongs to an explicit refresh.
func Evidence(ctx context.Context, home string, item advice.Item) (advice.Item, string) {
	const previous = "用量沿用最近一次容器统计。"
	name, root, err := volumeTarget(home, item)
	if err != nil {
		return item, err.Error() + previous
	}
	if name == "" {
		if item.Path == filepath.Join(home, "Library/Application Support/Kiri/vm/data.img") {
			return item, "宿主磁盘用量沿用最近一次扫描。"
		}
		return item, previous
	}
	socket := localSocket(root)
	child, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var v volume
	if socket == "" || readJSON(child, socket, "volumes/"+name, 1<<20, &v) != nil || v.Name != name {
		fallback := volume{Name: name}
		if VolumePurpose(item) == "" {
			item = fallback.describe(item, "本次未能核实容器引用。")
		}
		return item, "本地引擎未响应或原卷已变化。" + previous
	}
	return v.describe(item, v.checkReferences(child, socket)), previous
}

// Some engines omit CreatedAt and Compose labels in system/df. Use one
// bounded, read-only lookup for the batch, preserving df sizes/references.
// A replacement created since measurement must not inherit the old usage.
func (d *diskUsage) fillVolumeMetadata(ctx context.Context, socket string, started time.Time) {
	wanted := make(map[string]int)
	for i, v := range d.Volumes {
		if !validVolumeName(v.Name) || v.UsageData == nil || v.UsageData.Size <= 0 {
			continue
		}
		// Small project volumes are individual review targets, too. A
		// Compose-style separator only triggers metadata lookup; it grants
		// no ownership, eligibility, or removal permission on its own.
		if v.UsageData.Size < 128<<20 && v.project() == "" && v.logical() == "" && v.kind() == "" && !strings.Contains(v.Name, "_") {
			continue
		}
		if v.CreatedAt == "" || v.project() == "" && v.logical() == "" {
			wanted[v.Name] = i
		}
	}
	if len(wanted) == 0 {
		return
	}
	child, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var list struct{ Volumes []volume }
	if readJSON(child, socket, "volumes", 8<<20, &list) != nil {
		return
	}
	counts := map[string]int{}
	for _, v := range list.Volumes {
		counts[v.Name]++
	}
	for _, v := range list.Volumes {
		index, ok := wanted[v.Name]
		if !ok || counts[v.Name] != 1 {
			continue
		}
		created, err := time.Parse(time.RFC3339, v.CreatedAt)
		if err != nil || created.Unix() <= 0 || created.After(started) {
			continue
		}
		dest := &d.Volumes[index]
		if dest.CreatedAt != "" && dest.CreatedAt != v.CreatedAt ||
			dest.project() != "" && dest.project() != v.project() ||
			dest.logical() != "" && dest.logical() != v.logical() {
			continue
		}
		dest.CreatedAt = v.CreatedAt
		dest.Labels.Project = v.project()
		dest.Labels.Volume = v.logical()
	}
}
