package advice

import "path/filepath"

// Each path is a known cache leaf, never a profile root. Do not glob product
// versions: adjacent paths can include local history, settings and live data.
func extraCatalog() []candidate {
	const index = "只包含可重建的索引，建议先退出相关开发工具。首次打开项目时会重新索引。"
	const packages = "仅含已下载的组件安装包。请在更新完成后处理，离线时建议保留。"
	const graphics = "图形渲染缓存可重建，请先退出应用。"
	const update = "更新程序可能仍在使用这些文件，请先在应用内完成更新。"
	const logs = "诊断日志无法还原，如需排查故障请保留。"
	list := []candidate{
		{"Library/Application Support/Google/GoogleUpdater/crx_cache", "Google 更新包缓存", "cache", "chrome", true, packages},
		{"Library/Application Support/Google/Chrome/extensions_crx_cache", "Chrome 扩展安装包缓存", "cache", "chrome", true, packages},
		{"Library/Application Support/Google/Chrome/component_crx_cache", "Chrome 组件安装包缓存", "cache", "chrome", true, packages},
		{"Library/Application Support/Codex/component_crx_cache", "Codex 组件安装包缓存", "ai", "codex", true, packages},
		{"Library/Caches/goimports", "Go 导入路径索引", "cache", "go", true, index},
		{"Library/Caches/Jedi", "Python 补全索引", "cache", "python", true, index},
		{"Library/Caches/JetBrains/DataGrip2026.2/index", "DataGrip 2026.2 文件索引", "cache", "terminal", true, index},
		{"Library/Caches/JetBrains/DataGrip2026.2/caches", "DataGrip 2026.2 项目缓存", "cache", "terminal", true, index},
		{"Library/Caches/Homebrew/api", "Homebrew 软件包索引", "cache", "package", true, "可重新下载软件包列表。离线安装或更新期间请保留。"},
		{".npm/_prebuilds", "npm 预编译包缓存", "cache", "npm", true, packages},
		{"Library/Application Support/Code/CachedData", "VS Code 编译缓存", "cache", "terminal", true, "下次运行编辑器时会重新编译，请先退出 VS Code。"},
		{"Library/Application Support/LarkShell/CodeCache", "飞书代码缓存", "cache", "lark", true, "只包含可重建的代码缓存，建议先退出飞书。"},
		// These may contain a staged application or updater state. They are
		// deliberately visible but cannot be moved by the cleanup action.
		{"Library/Application Support/LarkShell/update/update.noindex", "飞书待安装应用", "cache", "lark", false, update},
		{"Library/Application Support/LarkShell/update/update_downloading", "飞书更新下载", "cache", "lark", false, update},
		{"Library/Caches/com.anysphere.sand.ShipIt", "ShipIt 更新暂存", "cache", "package", false, update},
		{".local/share/devin/cli/logs", "Devin 诊断日志", "ai", "terminal", false, logs},
		{"Library/Logs/MiniMax", "MiniMax 诊断日志", "ai", "minimax", false, logs},
		{"Library/Logs/com.openai.codex", "Codex 诊断日志", "ai", "codex", false, logs},
		{".local/share/opencode/log", "OpenCode 诊断日志", "ai", "terminal", false, logs},
	}
	for _, app := range []struct{ path, title, group, icon string }{
		{"ai.opencode.desktop", "OpenCode", "ai", "terminal"},
		{"Docker Desktop", "Docker Desktop", "cache", "package"},
	} {
		for _, leaf := range []struct{ path, title string }{
			{"Cache/Cache_Data", "资源缓存"}, {"Code Cache", "代码缓存"}, {"GPUCache", "图形缓存"},
		} {
			list = append(list, candidate{filepath.Join("Library/Application Support", app.path, leaf.path),
				app.title + " " + leaf.title, app.group, app.icon, true, "应用资源可重新生成，建议先退出应用。"})
		}
	}
	for _, app := range []struct{ path, title, group, icon string }{
		{"Codex", "Codex", "ai", "codex"},
		{"Antigravity", "Antigravity", "ai", "gemini"},
		{"Google/Chrome", "Chrome", "cache", "chrome"},
		{"LarkShell", "飞书", "cache", "lark"},
		{"Docker Desktop", "Docker Desktop", "cache", "package"},
	} {
		list = append(list, candidate{filepath.Join("Library/Application Support", app.path, "GraphiteDawnCache"),
			app.title + " 渲染缓存", app.group, app.icon, true, graphics})
	}
	return append(list,
		candidate{"Library/Application Support/Google/Chrome/GPUPersistentCache", "Chrome 持久图形缓存", "cache", "chrome", true, graphics},
		candidate{"Library/Application Support/Google/Chrome/Default/DawnWebGPUCache", "Chrome WebGPU 缓存", "cache", "chrome", true, graphics},
		candidate{"Library/Application Support/Codex/Default/Partitions/codex-browser-app/DawnWebGPUCache", "Codex 内置浏览器 WebGPU 缓存", "ai", "codex", true, graphics},
	)
}
