package advice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"kuri/internal/scan"
)

// Artifact is a single ignored file offered for individual review. The
// original server-side record, not a JSON round-trip, is required to act.
type Artifact struct {
	ID         string `json:"id"`
	Relative   string `json:"relative"`
	Kind       string `json:"kind"`
	Reason     string `json:"reason"`
	Size       int64  `json:"size"`
	Private    int64  `json:"private"`
	Modified   int64  `json:"modified"`
	Device     int32  `json:"-"`
	Inode      uint64 `json:"-"`
	ModifiedNS int64  `json:"-"`
	changedNS  int64
	logical    int64
	binding    string
}

const (
	artifactMinimum = 1_000_000
	artifactLimit   = 512
	artifactDepth   = 16
	// Darwin SF_DATALESS, SF_FIRMLINK, UF_HIDDEN, immutable and append-only.
	excludedFlags = 0x40000000 | 0x00800000 | 0x8000 | 0x60006
)

var (
	artifactChanged = errors.New("文件或工作树已变化，请重新核对本地产物")
	privateName     = regexp.MustCompile(`(?i)password|passwd|secret|credential|private|auth|token|cookie|session|keychain|vault|\.env|backup|back-up|database|sqlite|keystore|certificate|sensitive|config|settings|history|conversation|transcript|addressbook|密钥|密码|凭据|证书|会话|隐私|账号|备份|配置|数据库|源码|源代码`)
	excludedName    = regexp.MustCompile(`(?i)(^|[._/ -])(node_modules|vendor|pods|src|source|sources|code|repo|repos|keys?|api[ _-]?key|ssh|cert|id_rsa|id_ed25519|pem|p12|pfx|crt|cer|env|bak|dump|snapshot|db|sql|data|json|yaml|yml|toml|ini|cfg|conf|xml|plist|csv|js|jsx|ts|tsx|mjs|cjs|go|py|rs|java|kt|swift|c|cc|cpp|h|hpp|rb|sh|bash|zsh|ps1|lua|php|html|css|vue|md|txt|docx?|xlsx?|pdf)([._/ -]|$)`)
)

func artifactName(name string) bool {
	return name != "" && name[0] != '.' && utf8.ValidString(name) &&
		!strings.ContainsAny(name, "/\\:") && !strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) && !privateName.MatchString(name) && !excludedName.MatchString(name)
}

func artifactType(rel string) (kind, reason string) {
	base := filepath.Base(rel)
	if base == "trivy.db" && strings.Contains(rel, "/trivy-cache/") {
		return "工具缓存", "离线检查依赖此缓存，移走后需重新下载。"
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".ndjson", ".jsonl":
		kind, reason = "测试记录", "可能包含唯一的逐条运行结果，移走后无法直接回放。"
	case ".log":
		kind, reason = "日志", "日志无法重新生成，排查问题前请保留。"
	case ".part":
		kind, reason = "下载分片", "移走后可能无法断点续传，请先确认下载任务已结束。"
	case ".gz", ".xz", ".zip", ".bz2", ".zst", ".tar", ".tgz":
		kind, reason = "压缩包", "未检查包内文件，可能是唯一副本。请先核对来源和用途。"
	case ".deb", ".whl", ".rpm":
		kind, reason = "下载包", "离线安装可能依赖此包，移走前请确认可重新获取。"
	default:
		return "", ""
	}
	if !artifactName(base) {
		return "", ""
	}
	return kind, reason
}

type artifactRoot struct {
	tree     string
	dev      int32
	cutoff   int64
	excluded map[string]bool
	key      string
}

// Query the cached mount table only. Never follow a mounted subtree even
// when a nested volume happens to report the same backing device.
func artifactMounts(root string) (map[string]bool, error) {
	const nowait = 2 // MNT_NOWAIT
	n, err := syscall.Getfsstat(nil, nowait)
	if err != nil {
		return nil, err
	}
	list := make([]syscall.Statfs_t, n+8)
	n, err = syscall.Getfsstat(list, nowait)
	if err != nil || n >= len(list) {
		return nil, invalidTree
	}
	mounts := map[string]bool{}
	for _, m := range list[:n] {
		var name strings.Builder
		for _, b := range m.Mntonname {
			if b == 0 {
				break
			}
			name.WriteByte(byte(b))
		}
		p := strings.TrimPrefix(name.String(), "/System/Volumes/Data")
		if p == "" || p == "/" {
			continue
		}
		if root == p || strings.HasPrefix(root, p+"/") {
			return nil, invalidTree
		}
		if strings.HasPrefix(p, root+"/") {
			mounts[strings.ToLower(p)] = true
		}
	}
	return mounts, nil
}

// A case-insensitive lookup can find .LOCAL for .local. Inspect the actual
// entries at the root only and reject ambiguous or aliased names.
func exactLocal(ctx context.Context, tree string) bool {
	const noFollowAny = 0x20000000
	fd, err := syscall.Open(tree, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|noFollowAny, 0)
	if err != nil {
		return false
	}
	dir := os.NewFile(uintptr(fd), tree)
	defer dir.Close()
	found := false
	for ctx.Err() == nil {
		names, err := dir.Readdirnames(256)
		for _, name := range names {
			if strings.EqualFold(name, ".local") {
				if found || name != ".local" {
					return false
				}
				found = true
			}
		}
		if err != nil {
			return err == io.EOF && found
		}
	}
	return false
}

func artifactScope(ctx context.Context, home string, tree Item) (artifactRoot, error) {
	var root artifactRoot
	if err := ctx.Err(); err != nil {
		return root, err
	}
	if tree.Group != "worktree" || tree.Action != "reveal" || tree.ID != id(tree.Path) || !validHome(home) || !knownTree(home, tree.Path) {
		return root, invalidTree
	}
	local := filepath.Join(tree.Path, ".local")
	excluded, err := artifactMounts(local)
	if err != nil {
		return root, invalidTree
	}
	info, err := os.Lstat(tree.Path)
	if err != nil || !info.IsDir() || !available(home, tree.Path) || (tree.Inode != 0 && !tree.SameDirectory(info)) {
		return root, invalidTree
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Flags&excludedFlags != 0 || !available(home, local) || !exactLocal(ctx, tree.Path) {
		return root, invalidTree
	}
	main, head, err := registeredCheckout(ctx, home, tree.Path, excluded)
	if err != nil {
		return root, err
	}
	// Do not depend on status or a clean working tree. The entire .local
	// directory must be ignored, absent from both index and committed tree.
	if _, err := git(ctx, tree.Path, "check-ignore", "-q", "--", ".local"); err != nil {
		return root, invalidTree
	}
	entries, err := git(ctx, tree.Path, "ls-tree", "--name-only", "-z", "HEAD")
	if err != nil {
		return root, invalidTree
	}
	for _, name := range strings.Split(entries, "\x00") {
		if strings.EqualFold(name, ".local") {
			return root, invalidTree
		}
	}
	root = artifactRoot{
		tree: tree.Path, dev: st.Dev, excluded: excluded, cutoff: time.Now().Add(-72 * time.Hour).UnixNano(),
		key: id(fmt.Sprintf("%s\x00%s\x00%s\x00%d", tree.ID, main, head, st.Ino)),
	}
	return root, ctx.Err()
}

func (s artifactRoot) directory(rel, key string) (string, bool) {
	name := filepath.Base(rel)
	// Only the well-known scanner cache may descend through a "db" folder.
	if rel != ".local" && !(name == "db" && filepath.Base(filepath.Dir(rel)) == "trivy-cache") && !artifactName(name) {
		return "", false
	}
	p := filepath.Join(s.tree, rel)
	var st syscall.Stat_t
	if s.excluded[strings.ToLower(p)] || syscall.Lstat(p, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFDIR ||
		st.Dev != s.dev || st.Flags&excludedFlags != 0 {
		return "", false
	}
	for _, marker := range []string{".git", ".hg", ".svn", "HEAD"} {
		if _, err := os.Lstat(filepath.Join(p, marker)); !os.IsNotExist(err) {
			return "", false
		}
	}
	return id(fmt.Sprintf("%s\x00%d", key, st.Ino)), true
}

func (s artifactRoot) inspect(rel, key string) (Artifact, bool) {
	kind, reason := artifactType(rel)
	if kind == "" {
		return Artifact{}, false
	}
	p := filepath.Join(s.tree, rel)
	var st syscall.Stat_t
	if s.excluded[strings.ToLower(p)] || syscall.Lstat(p, &st) != nil || st.Dev != s.dev ||
		st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Nlink != 1 || st.Flags&excludedFlags != 0 ||
		st.Size < artifactMinimum || st.Blocks*512 < artifactMinimum || st.Mtimespec.Nano() > s.cutoff {
		return Artifact{}, false
	}
	meta, err := scan.Metadata(p)
	var after syscall.Stat_t
	if err != nil || meta.Dir || meta.Unknown != 0 || meta.Private <= 0 || meta.Size != st.Blocks*512 ||
		syscall.Lstat(p, &after) != nil || after.Ino != st.Ino || after.Dev != st.Dev || after.Ctimespec != st.Ctimespec ||
		after.Mtimespec != st.Mtimespec || after.Nlink != 1 || after.Size != st.Size || after.Blocks != st.Blocks {
		return Artifact{}, false
	}
	return Artifact{
		ID: id(p), Relative: rel, Kind: kind, Reason: reason, Size: meta.Size, Private: meta.Private,
		Modified: st.Mtimespec.Sec, ModifiedNS: st.Mtimespec.Nano(), Device: st.Dev, Inode: st.Ino,
		changedNS: st.Ctimespec.Nano(), logical: st.Size, binding: key,
	}, true
}

func compareArtifact(a, b Artifact) int {
	if a.Private != b.Private {
		if a.Private > b.Private {
			return -1
		}
		return 1
	}
	return strings.Compare(a.Relative, b.Relative)
}

// Artifacts enumerates a bounded set of candidates without opening any file
// content. It never grants permission to move a directory or an entire tree.
func Artifacts(ctx context.Context, home string, tree Item) ([]Artifact, error) {
	result := []Artifact{}
	s, err := artifactScope(ctx, home, tree)
	if err != nil {
		return result, ctx.Err()
	}
	dirsLeft, entriesLeft := 8192, 250000
	var walk func(string, string, int)
	walk = func(rel, key string, depth int) {
		if depth > artifactDepth || dirsLeft <= 0 || entriesLeft <= 0 || ctx.Err() != nil {
			return
		}
		dirsLeft--
		key, ok := s.directory(rel, key)
		if !ok {
			return
		}
		const noFollowAny = 0x20000000 // Darwin O_NOFOLLOW_ANY
		fd, err := syscall.Open(filepath.Join(tree.Path, rel), syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|noFollowAny, 0)
		if err != nil {
			return
		}
		f := os.NewFile(uintptr(fd), filepath.Join(tree.Path, rel))
		defer f.Close()
		for entriesLeft > 0 && ctx.Err() == nil {
			items, err := f.ReadDir(min(512, entriesLeft))
			if err != nil && err != io.EOF {
				return
			}
			entriesLeft -= len(items)
			for _, entry := range items {
				if ctx.Err() != nil {
					return
				}
				if entry.IsDir() {
					walk(filepath.Join(rel, entry.Name()), key, depth+1)
				} else if entry.Type().IsRegular() {
					candidate, ok := s.inspect(filepath.Join(rel, entry.Name()), key)
					if !ok {
						continue
					}
					result = append(result, candidate)
					if len(result) >= 2*artifactLimit {
						slices.SortFunc(result, compareArtifact)
						result = result[:artifactLimit]
					}
				}
			}
			if len(items) == 0 || err == io.EOF {
				return
			}
		}
	}
	walk(".local", s.key, 0)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(result, compareArtifact)
	return result[:min(len(result), artifactLimit)], nil
}

// RecheckArtifact revalidates Git, the enclosing directories and this exact
// file. It never enumerates sibling files or remeasures the full worktree.
func RecheckArtifact(ctx context.Context, home string, tree Item, file Artifact) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rel := file.Relative
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || !strings.HasPrefix(rel, ".local/") ||
		file.Inode == 0 || file.binding == "" || file.ID != id(filepath.Join(tree.Path, rel)) {
		return artifactChanged
	}
	parts := strings.Split(rel, "/")
	if len(parts) > artifactDepth+2 {
		return artifactChanged
	}
	s, err := artifactScope(ctx, home, tree)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return artifactChanged
	}
	dir, key := "", s.key
	for _, name := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, name)
		next, ok := s.directory(dir, key)
		if !ok {
			return artifactChanged
		}
		key = next
	}
	now, ok := s.inspect(rel, key)
	if !ok || now != file {
		return artifactChanged
	}
	return ctx.Err()
}
