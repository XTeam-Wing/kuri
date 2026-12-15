package advice

import "path/filepath"

type candidate struct {
	rel, name, group, icon string
	rebuild                bool
	reason                 string
}

// Authorize only specific subdirectories, never the application or profile
// root. Unknown updaters, downloads and session directories stay out.
func catalog() []candidate {
	const download = "可重新下载，首次使用需要联网。"
	const build = "下次构建会重新生成，首次编译可能较慢。"
	const browser = "仅包含浏览器资源缓存，建议先退出浏览器。"
	const runtime = "工具运行时可能仍被项目引用，建议保留。"
	const model = "可能包含离线模型和本地版本，建议先核对使用情况。"
	list := []candidate{
		{".npm/_cacache", "npm 下载缓存", "cache", "npm", true, download},
		{"Library/Caches/pnpm", "pnpm 下载与临时运行缓存", "cache", "pnpm", true, "含 dlx 临时包，先结束正在运行的临时命令。"},
		{"Library/Caches/go-build", "Go 构建缓存", "cache", "go", true, build},
		{"Library/Caches/trivy/db", "Trivy 数据库缓存", "cache", "package", true, download},
		{".local/share/devin/cli/_versions/_download", "Devin 命令行下载缓存", "ai", "terminal", true, "可重新下载，更新过程中请勿移动。"},
		{".npm/_npx", "npx 临时安装包", "cache", "npm", true, "可按需重新安装，先结束 npx 任务。"},
		{".nvm/.cache", "Node.js 安装包缓存", "cache", "npm", true, download},
		{"Library/Caches/node-gyp", "Node.js 编译头文件", "cache", "npm", true, download},
		{"Library/Caches/Yarn", "Yarn 下载缓存", "cache", "package", true, download},
		{".cache/yarn", "Yarn 包缓存", "cache", "package", true, download},
		{"Library/Caches/bun", "Bun 下载缓存", "cache", "package", true, download},
		{".bun/install/cache", "Bun 包存储", "deps", "package", false, runtime},
		{"Library/Caches/gopls", "Go 语言服务缓存", "cache", "go", true, build},
		{"Library/Caches/golangci-lint", "Go 静态检查缓存", "cache", "go", true, build},
		{"Library/Caches/Go/imports", "Go 导入索引", "cache", "go", true, build},
		{"Library/Caches/pip", "pip 下载缓存", "cache", "python", true, download},
		{".cache/pip", "pip 包缓存", "cache", "python", true, download},
		{".cache/uv", "uv 包与工具缓存", "deps", "python", false, "工具或环境可能引用共享文件，建议通过 uv 管理。"},
		{"Library/Caches/Google/Chrome", "Chrome 资源缓存", "cache", "chrome", true, browser},
		{"Library/Caches/Google/Chrome-headless", "Chrome 无头浏览器缓存", "cache", "chrome", true, browser},
		{"Library/Caches/Microsoft Edge", "Edge 资源缓存", "cache", "chrome", true, browser},
		{"Library/Caches/Firefox/Profiles", "Firefox 资源缓存", "cache", "chrome", true, browser},
		{"Library/Caches/BraveSoftware/Brave-Browser", "Brave 资源缓存", "cache", "chrome", true, browser},
		{"Library/Caches/ms-playwright", "Playwright 浏览器", "deps", "playwright", false, "已安装的浏览器可能被自动化测试使用，按版本检查。"},
		{".cache/puppeteer", "Puppeteer 浏览器", "deps", "chrome", false, "可能仍被本地项目使用，建议按浏览器版本检查。"},
		{"Library/Caches/Homebrew/downloads", "Homebrew 下载缓存", "cache", "package", true, download},
		{"Library/Caches/Homebrew/bootsnap", "Homebrew 启动缓存", "cache", "package", true, build},
		{"Library/Caches/electron", "Electron 安装包缓存", "cache", "package", true, download},
		{"Library/Caches/electron-builder", "Electron 打包工具缓存", "cache", "package", true, download},
		{"Library/Developer/Xcode/DerivedData", "Xcode 构建与索引", "cache", "package", true, build},
		{"Library/Caches/com.tencent.xinWeChat/org.sparkle-project.Sparkle", "微信更新安装包", "cache", "wechat", false, "微信自动更新程序可能正在使用这些文件，建议先确认更新状态。"},
		{"Library/Caches/LarkShell", "飞书应用缓存", "cache", "lark", false, "建议在飞书内核对离线文件和缓存。"},
		{".codex/cache", "Codex 工具目录索引", "ai", "codex", false, "应用目录与工具索引，离线时可能仍需使用。"},
		{".cache/opencode/bin", "OpenCode 工具运行时", "ai", "terminal", false, runtime},
		{"Library/Caches/cursor-compile-cache", "Cursor 编译缓存", "ai", "terminal", true, build},
		{".cache/codex-runtimes", "Codex 工作区运行时", "ai", "codex", false, runtime},
		{".gemini/antigravity/cache", "Antigravity 本地缓存", "ai", "gemini", false, "混合缓存目录，建议在应用内检查。"},
		{".cache/huggingface/hub", "Hugging Face 模型", "ai", "package", false, model},
		{".cache/modelscope/models", "ModelScope 模型", "ai", "package", false, model},
		{".ollama/models", "Ollama 模型", "ai", "package", false, model},
		{".lmstudio/models", "LM Studio 模型", "ai", "package", false, model},
		{".cache/torch/hub", "PyTorch 模型", "ai", "python", false, model},
	}
	for _, profile := range []struct{ dir, title string }{
		{"Default", "主窗口"},
		{"Default/Partitions/codex-browser-app", "内置浏览器"},
		{"codex-browser-app", "独立浏览器"},
	} {
		for _, cache := range []struct{ dir, title string }{{"Cache", "资源缓存"}, {"Code Cache", "代码缓存"}} {
			list = append(list, candidate{filepath.Join("Library/Caches/Codex", profile.dir, cache.dir), "Codex " + profile.title + cache.title, "ai", "codex", true, "缓存可重建，建议先退出 Codex。"})
		}
	}
	for _, app := range []struct{ dir, icon string }{
		{"Codex", "codex"}, {"MiniMax", "minimax"}, {"Antigravity", "gemini"}, {"Cursor", "terminal"}, {"Claude", "terminal"}, {"Code", "terminal"},
	} {
		for _, cache := range []struct{ dir, title string }{
			{"Cache/Cache_Data", "资源缓存"}, {"Code Cache", "代码缓存"}, {"GPUCache", "图形缓存"},
		} {
			list = append(list, candidate{filepath.Join("Library/Application Support", app.dir, cache.dir), app.dir + " " + cache.title, "ai", app.icon, true, "仅清理可重建的应用资源，建议先退出应用。"})
		}
	}
	for _, updater := range []struct{ dir, title, icon string }{
		{"@mmx-agentelectron-updater", "MiniMax", "minimax"}, {"bitwarden-updater", "Bitwarden", "package"},
		{"termius-updater", "Termius", "terminal"}, {"alma-native-updater", "Alma", "terminal"},
	} {
		list = append(list, candidate{filepath.Join("Library/Caches", updater.dir, "pending"), updater.title + " 更新包", "cache", updater.icon, true, "待安装更新可重新下载，更新进行中请勿移动。"})
	}
	list = append(list, extraCatalog()...)
	// Large dependency stores go last to keep time-to-first-result low.
	return append(list,
		candidate{"Library/pnpm/store", "pnpm 共享存储", "deps", "pnpm", false, "项目可能引用共享依赖，目录大小不等于可释放空间。"},
		candidate{"go/pkg/mod", "Go 模块与工具链", "deps", "go", false, "包含依赖源码与自动下载的工具链，离线或私有模块可能无法恢复。"},
	)
}
