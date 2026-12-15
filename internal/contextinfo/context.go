// Package contextinfo derives local, display-only worktree labels. The index
// holds no conversation bodies, raw titles, author names or commit messages.
package contextinfo

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Context struct {
	Purpose    string `json:"purpose"`
	Source     string `json:"source"`
	Threads    int    `json:"threads"`
	LastActive int64  `json:"lastActive"`
	Pinned     bool   `json:"pinned"`
	Commit     string `json:"commit"`
	Subject    string `json:"subject"`

	// A branch switch changes attribution, not the physical files a thread
	// might still need. Keep these guards out of JSON and task summaries.
	otherPinned     bool
	otherLastActive int64
}

// Protection is shared by display-time recommendations and live checks.
// Only matching threads contribute to the public thread count and timestamps.
func (c Context) Protection(now time.Time) string {
	cutoff := now.Add(-72 * time.Hour).Unix()
	switch {
	case c.Pinned:
		return "关联的 Codex 会话已置顶，已保护。"
	case c.otherPinned:
		return "同一工作目录下其他分支的 Codex 会话已置顶，已保护。"
	case c.LastActive > 0 && c.LastActive > cutoff:
		return "关联的 Codex 会话近三天内有活动，已保护。"
	case c.otherLastActive > 0 && c.otherLastActive > cutoff:
		return "同一工作目录下其他分支的 Codex 会话近三天内有活动，已保护。"
	default:
		return ""
	}
}

type thread struct {
	dir, branch, purpose, source string
	updated                      int64
	pinned, archived             bool
}

// Index is immutable after Load and can be queried by concurrent workers.
type Index struct {
	home    string
	threads []thread
	ready   bool
}

// MetadataOK distinguishes a missing optional Codex installation from a
// present but unreadable or incomplete local index.
func (index *Index) MetadataOK() bool { return index != nil && index.ready }

var stateName = regexp.MustCompile(`^state_([0-9]+)\.sqlite$`)

func directory(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	st, err := os.Stat(real)
	if err != nil || !st.IsDir() {
		return ""
	}
	return real
}

func under(root, path string) bool {
	return root != "" && (root == path || strings.HasPrefix(path, root+"/"))
}

// Use one current schema, not the union of historical databases that can
// contain duplicate migrations. Never open a symlinked database or sidecar.
func stateFile(home string) string {
	dir := filepath.Join(home, ".codex")
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return ""
	}
	entries, _ := os.ReadDir(dir)
	version := -1
	var path string
	for _, entry := range entries {
		match := stateName.FindStringSubmatch(entry.Name())
		if match == nil || !entry.Type().IsRegular() {
			continue
		}
		if v, err := strconv.Atoi(match[1]); err == nil && v > version {
			version, path = v, filepath.Join(dir, entry.Name())
		}
	}
	if path == "" {
		return ""
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		st, err := os.Lstat(path + suffix)
		if suffix != "" && os.IsNotExist(err) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return ""
		}
	}
	return path
}

func query(ctx context.Context, path, sql string, out any) bool {
	cmd := exec.CommandContext(ctx, "/usr/bin/sqlite3", "-init", "/dev/null", "-batch", "-readonly", "-bail", "-json", path,
		"PRAGMA trusted_schema=OFF; PRAGMA query_only=ON; PRAGMA temp_store=MEMORY; "+sql)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/var/empty", "LANG=C"}
	data, err := cmd.Output()
	return err == nil && (len(data) == 0 || json.Unmarshal(data, out) == nil)
}

func unixSeconds(n int64) int64 {
	if n >= 1_000_000_000_000 {
		n /= 1000
	}
	if n <= 0 || n > time.Now().Add(24*time.Hour).Unix() {
		return 0
	}
	return n
}

// Load queries only the seven allowlisted thread metadata columns. Older
// schemas may omit optional fields. Never fall back to transcript files.
func Load(ctx context.Context, home string) *Index {
	index := &Index{home: directory(home)}
	if index.home == "" || index.home == "/" || ctx.Err() != nil {
		return index
	}
	path := stateFile(index.home)
	if path == "" {
		dir := filepath.Join(index.home, ".codex")
		info, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			index.ready = true
		} else if err == nil && info.IsDir() {
			entries, readErr := os.ReadDir(dir)
			index.ready = readErr == nil
			for _, e := range entries {
				if stateName.MatchString(e.Name()) {
					index.ready = false
					break
				}
			}
		}
		return index
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var fields []struct{ Name string }
	if !query(ctx, path, `SELECT name FROM pragma_table_info('threads')
		WHERE name IN ('cwd','name','title','updated_at','git_branch','is_pinned','archived')
		AND EXISTS (SELECT 1 FROM sqlite_schema WHERE type='table' AND name='threads')`, &fields) {
		return index
	}
	has := map[string]bool{}
	for _, f := range fields {
		has[f.Name] = true
	}
	if !has["cwd"] {
		return index
	}
	var cols []string
	for _, name := range []string{"cwd", "name", "title", "updated_at", "git_branch", "is_pinned", "archived"} {
		if !has[name] {
			continue
		}
		switch name {
		case "name", "title":
			cols = append(cols, "CASE WHEN length("+name+")<=80 THEN "+name+" END AS "+name)
		case "updated_at", "is_pinned", "archived":
			cols = append(cols, "CAST("+name+" AS INTEGER) AS "+name)
		default:
			cols = append(cols, name)
		}
	}
	var rows []struct {
		Cwd, Name, Title string
		Updated          int64  `json:"updated_at"`
		Branch           string `json:"git_branch"`
		Pinned           int    `json:"is_pinned"`
		Archived         int
	}
	if !query(ctx, path, "SELECT "+strings.Join(cols, ",")+" FROM threads WHERE cwd LIKE '/%' AND length(cwd)<=4096", &rows) {
		return index
	}
	paths := map[string]string{}
	for _, r := range rows {
		if ctx.Err() != nil {
			break
		}
		if !under(index.home, filepath.Clean(r.Cwd)) && !under(filepath.Clean(home), filepath.Clean(r.Cwd)) {
			continue
		}
		dir, found := paths[r.Cwd]
		if !found {
			dir = directory(r.Cwd)
			paths[r.Cwd] = dir
		}
		if !under(index.home, dir) {
			continue
		}
		t := thread{dir: dir, branch: strings.TrimPrefix(r.Branch, "refs/heads/"), updated: unixSeconds(r.Updated), pinned: r.Pinned != 0, archived: r.Archived != 0}
		if t.purpose = summary(r.Name); t.purpose != "" {
			t.source = "Codex 任务名归纳"
		} else if t.purpose = summary(r.Title); t.purpose != "" {
			t.source = "Codex 标题归纳"
		}
		index.threads = append(index.threads, t)
	}
	index.ready = ctx.Err() == nil
	return index
}

// Never match siblings, ancestors or a nested checkout with its own .git.
func sameTree(root, dir string) bool {
	if !under(root, dir) {
		return false
	}
	for dir != root {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
			return false
		}
		dir = filepath.Dir(dir)
	}
	return true
}

func (t thread) preferredTo(other thread) bool {
	if t.archived != other.archived {
		return !t.archived
	}
	if t.pinned != other.pinned {
		return t.pinned
	}
	if t.updated != other.updated {
		return t.updated > other.updated
	}
	return t.source == "Codex 任务名归纳" && other.source != "Codex 任务名归纳"
}

func (index *Index) Lookup(ctx context.Context, path, branch string) Context {
	out := Context{Purpose: "用途待确认", Source: "未找到可核实的任务信息"}
	if index == nil || ctx.Err() != nil {
		return out
	}
	root := directory(path)
	if !under(index.home, root) || root == index.home {
		return out
	}
	branch = strings.TrimPrefix(branch, "refs/heads/")
	if branch == "分离 HEAD" || branch == "HEAD" {
		branch = ""
	}
	meta := gitHead(ctx, root)
	out.Commit, out.Subject = meta.sha, meta.subject
	if meta.sha != "" {
		branch = meta.branch
	}
	var best thread
	for _, t := range index.threads {
		if !sameTree(root, t.dir) {
			continue
		}
		if t.branch != "" && t.branch != "HEAD" && t.branch != branch {
			out.otherPinned = out.otherPinned || t.pinned
			out.otherLastActive = max(out.otherLastActive, t.updated)
			continue
		}
		out.Threads++
		out.LastActive = max(out.LastActive, t.updated)
		out.Pinned = out.Pinned || t.pinned
		if t.purpose != "" && (best.purpose == "" || t.preferredTo(best)) {
			best = t
		}
	}
	branchLabel := describe(branch, true)
	slug := taskSlug(index.home, root)
	slugLabel := describe(slug, true)
	switch {
	case best.purpose != "" && !weak(best.purpose):
		out.Purpose, out.Source = best.purpose, best.source
		if best.archived {
			out.Source += "（已归档）"
		}
	case branchLabel != "" && !weak(branchLabel):
		out.Purpose, out.Source = branchLabel, "Git 分支名推断"
		// A release branch need not describe what was delivered. Keep the
		// independent slug hint visibly separate from the version marker.
		if strings.Contains(branchLabel, "发布 v") && !weak(slugLabel) && !strings.Contains(slugLabel, "发布") {
			out.Purpose, out.Source = slugLabel+" · "+branchLabel, "目录与分支名推断"
		}
	case slugLabel != "" && !weak(slugLabel):
		out.Purpose, out.Source = slugLabel, "工作树目录名推断"
	case meta.sha != "" && branch == "":
		if local := artifactPurpose(root); local != "" {
			out.Purpose, out.Source = local, "本地工作目录与产物名推断"
		} else if best.purpose != "" {
			out.Purpose, out.Source = best.purpose, best.source
		} else {
			out.Source = "分离 HEAD，提交不能确定本目录用途"
		}
	case best.purpose != "":
		out.Purpose, out.Source = best.purpose, best.source
	case meta.subject != "" && !meta.merge && branch != "main" && branch != "master":
		out.Purpose, out.Source = meta.subject, "Git 最近提交参考"
	case out.Threads > 0:
		out.Source = "目录关联到 Codex，任务用途不明确"
	}
	return out
}

type head struct {
	sha, subject, branch string
	merge                bool
}

// A single local log record. Disable optional writes, hooks, signatures,
// lazy fetches and protocols. Never request the author, body, diff or notes.
func gitHead(ctx context.Context, root string) head {
	st, err := os.Lstat(filepath.Join(root, ".git"))
	if err != nil || !(st.IsDir() || st.Mode().IsRegular()) {
		return head{}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	local := func(args ...string) ([]byte, error) {
		opts := []string{"--no-optional-locks", "--no-replace-objects", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}
		cmd := exec.CommandContext(ctx, "/usr/bin/git", append(opts, args...)...)
		cmd.Dir = root
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/var/empty", "LANG=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0"}
		return cmd.Output()
	}
	data, err := local("log", "-1", "--no-notes", "--no-show-signature", "--no-patch", "--format=%H%x00%ct%x00%P%x00%s", "HEAD", "--")
	fields := strings.Split(strings.TrimSuffix(string(data), "\n"), "\x00")
	if err != nil || len(fields) != 4 || len(fields[0]) < 12 {
		return head{}
	}
	h := head{sha: fields[0][:10], merge: strings.Contains(fields[2], " ") || strings.HasPrefix(strings.ToLower(fields[3]), "merge ")}
	when, _ := strconv.ParseInt(fields[1], 10, 64)
	if unixSeconds(when) > 0 {
		h.subject = summary(fields[3])
	}
	if branch, err := local("symbolic-ref", "-q", "--short", "HEAD"); err == nil {
		h.branch = strings.TrimSpace(string(branch))
	}
	return h
}
