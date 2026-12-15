package advice

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"kuri/internal/scan"
)

func owner(home, dir string) string {
	rel, _ := filepath.Rel(home, dir)
	switch strings.Split(rel, "/")[0] {
	case ".codex", ".codex-workspaces":
		return "Codex"
	case ".gemini", ".antigravity":
		return "Antigravity"
	}
	return "Git"
}

func composition(root scan.Entry) [4]Part {
	var parts [4]Part
	count := 0
	for _, child := range root.Children {
		if !child.Dir || child.Size == 0 {
			continue
		}
		title := child.Name
		switch child.Name {
		case ".local":
			for _, nested := range child.Children {
				if nested.Dir && nested.Size > child.Size/4 {
					switch nested.Name {
					case "tests", "reports", "runtime", "build", "cache", "coverage", "debug", "artifacts", "logs":
						title += "（含 " + nested.Name + "）"
					}
					break
				}
			}
		case "web", "frontend", "backend", "client", "server", "app":
			for _, nested := range child.Children {
				if nested.Dir && nested.Name == "node_modules" && nested.Size > child.Size*9/10 {
					title += "（主要为依赖）"
				}
			}
		case "bin", "docs", "outputs", "node_modules", "storage", "logs", "src", "packages", "dist", "build", "assets", "internal", "design", "pkg", "model", "generated", "deploy", "cmd", "tools", "config", "lib", "tests", "worker", "vendor", "test", "data", "scripts", "coverage", "target", "examples":
		default:
			title = "其他目录"
		}
		parts[count] = Part{title, child.Size, child.Private}
		count++
		if count == len(parts) {
			break
		}
	}
	return parts
}

func remnants(ctx context.Context, home string, publish func(Item)) {
	for _, rel := range []string{".codex/worktrees", ".codex-workspaces/worktrees"} {
		base := filepath.Join(home, rel)
		if !available(home, base) {
			continue
		}
		entries, _ := os.ReadDir(base)
		for _, entry := range entries {
			if ctx.Err() != nil {
				return
			}
			if !entry.IsDir() {
				continue
			}
			dir := filepath.Join(base, entry.Name())
			children, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			checkout := false
			for _, child := range children {
				if !child.IsDir() && child.Name() != ".git" {
					continue
				}
				meta := filepath.Join(dir, child.Name(), ".git")
				if child.Name() == ".git" {
					meta = filepath.Join(dir, ".git")
				}
				if _, err := os.Lstat(meta); err == nil {
					checkout = true
					break
				}
			}
			if checkout {
				continue
			}
			detail, err := scan.Tree(ctx, dir, 1)
			if err != nil || !detail.Dir {
				continue
			}
			item := fromEntry(detail, "Codex 目录 · "+entry.Name(), "worktree", "codex")
			item.Origin = "Codex"
			item.Parts = composition(detail)
			item.Risk = "keep"
			item.Reason = fmt.Sprintf("未发现 Git 登记，目录中有 %d 个文件，需人工检查。", detail.Files)
			if detail.Size == 0 && detail.Errors == 0 {
				item.Reason = "只发现空目录或零字节标记，不占用可回收数据块。"
			}
			publish(item)
		}
	}
}
