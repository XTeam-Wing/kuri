<div align="center">
  <img src="web/icon.png" width="104" height="104" alt="栗子松鼠">
  <h1>栗子 · Kuri</h1>
  <p><strong>给 Mac 开发者的磁盘清理工具</strong></p>
  <p>看清哪些目录占空间，哪些文件能重建，哪些工作还没提交。</p>
  <p>
    <a href="https://github.com/XTeam-Wing/kuri/actions/workflows/macos.yml"><img src="https://github.com/XTeam-Wing/kuri/actions/workflows/macos.yml/badge.svg" alt="macOS 构建状态"></a>
    <img src="https://img.shields.io/badge/macOS-13%2B-23242c?logo=apple" alt="macOS 13 及以上">
    <img src="https://img.shields.io/badge/Go-1.25%2B-087d99?logo=go&logoColor=white" alt="Go 1.25 及以上">
  </p>
  <p>
    <a href="https://github.com/XTeam-Wing/kuri/releases">下载发行版</a> ·
    <a href="https://github.com/XTeam-Wing/kuri/actions/workflows/macos.yml">最近构建</a> ·
    <a href="docs/guide.md">使用指南</a> ·
    <a href="#从源码构建">从源码构建</a>
  </p>
</div>

![栗子主界面展示缓存用途、清理影响、目录占用和独占空间](docs/images/overview.png)

一棵很久没打开的工作树，可能还留着没提交的代码。一份看起来很大的依赖目录，也可能和其他项目共享了大部分数据。栗子把**目录用途、清理影响和独占空间**放在一起，方便你在移动文件前做决定。

## 安装

在「关于本机」查看芯片类型，选择对应的安装包。每次推送到 `master` 都会生成两种 Mac 构建。打开 [Actions](https://github.com/XTeam-Wing/kuri/actions/workflows/macos.yml) 中成功的运行，下载 **Kuri-macOS** 产物。正式版本也会列在 [Releases](https://github.com/XTeam-Wing/kuri/releases)。

| Mac | 拖拽安装 | 解压使用 |
| --- | --- | --- |
| Apple 芯片（M 系列） | `Kuri-macOS-arm64.dmg` | `Kuri-macOS-arm64.zip` |
| Intel 处理器 | `Kuri-macOS-amd64.dmg` | `Kuri-macOS-amd64.zip` |

打开 DMG 后，将 **Kuri.app** 拖到 **Applications**。当前构建使用临时签名，未经 Apple 公证，macOS 可能阻止首次打开。也可以在本机自行构建。下载整套产物后，在解压目录执行 `shasum -a 256 -c SHA256SUMS` 可核对文件完整性。

## 先看哪里值得整理

点首页底部的 **清理建议**，可直接查看废纸篓记录、工作树产物、需单独确认的应用与依赖、临时目录以及 Docker。**清理记录** 会按文件身份核实哪些项目仍在废纸篓，并按移入时的独占空间排序。未登记的项目仅计数，已恢复或找不到的项目不计入。

**空间地图**按文件实际分配的空间绘制。点击色块逐层查看，切换到列表可按大小排序。遇到已识别的目录，点击「AI 总结」查看用途和移走后的影响。

![空间地图中的文件夹面积图、目录列表和独占空间](docs/images/map.png)

| 目标 | 栗子会检查什么 | 如何处理 |
| --- | --- | --- |
| Go、npm、浏览器、编辑器和 AI 工具缓存 | 重建条件、更新时间、进程占用 | 预览稳妥或深度方案 |
| 模型、开发运行时和共享依赖 | 离线依赖、独占空间、占用情况 | 保留建议与手动操作分开，支持单独核对 |
| 临时工作目录 | 所属用户、文件类型、同批活动、进程占用 | 空目录和部分旧产物可批量核对，其他符合条件的目录单独确认 |
| 项目里的 `node_modules` | Git 忽略规则、依赖清单、锁文件、独占空间 | 符合条件才会进入深度方案 |
| Codex 和其他 Git 工作树 | 本地分支、提交、改动、忽略项、关联会话 | 单独整理产物，或逐棵核对整树 |
| Docker / Kiri | 旧镜像、容器写入层、构建缓存和数据卷 | 仅展示，引擎用量与虚拟磁盘分开统计 |

**稳妥方案**只选择至少七天未改动的低风险缓存。**深度方案**还会列出近期可重建缓存，以及至少七天未改动、独占空间达到 10 MB 的项目依赖。两种方案都先显示清单，允许逐项移出。

## 建议保留的项目也能手动移除吗？

可以。打开「智能清理 → AI 工具」，按占用排序。标有「手动移除」的项目有两个独立入口。

- **AI 分析** 先在本机核对目录，再由你启用的 API 解释用途和移除影响。未配置时会打开服务设置，普通详情和手动移除始终可用。
- **手动移除** 直接进入核对页。确认范围和路径，输入完整目录名后才能移至废纸篓。ModelScope 可以按模型选择，也可以移走整个模型库。先核对训练或开发任务是否还依赖这些文件。

手动项不会进入一键方案。显示「使用中」时，先保存工作，退出占用文件的程序，再重新扫描。

## 一次看清成批出现的目录

打开 **AI 归类**。代码目录按本地 Git 登记关联到主仓库，显示分支、不同提交数、未提交改动和可核对的产物。前缀相似的目录可能分别在做不同的工作。

![按仓库查看工作树和各自的整理方式](docs/images/organize-code.png)

「临时文件」分别统计 `/tmp` 和当前用户的临时目录。可按用途、来源或前缀查找，用「单独确认」筛出需要逐项决定的工作目录。空目录数量很多时，先看独占字节再决定是否值得整理。

![按来源和用途筛选临时文件并预览所选项](docs/images/organize-temp.png)

## 看懂每一棵工作树

在「工作树」中选择「只看 Codex」。项目详情会列出用途依据、最近关联活动、未提交的改动和占用最大的子目录。通过分支或产物判断的用途标为「推测」，证据不足时标为「待确认」。

| 你想做什么 | 在「工作树」中操作 |
| --- | --- |
| 代码还在改，想先腾出空间 | 点「可整理产物」，再点某一行的「整理产物」。只勾选已核对的日志、安装包、压缩包或测试记录，保留工作树和代码 |
| 已经完成开发，想移走整个目录 | 点「可核对整树」。栗子先检查本地合入状态、忽略项和占用，移动前再次核对，保留分支 |
| 确认为什么不能移动 | 点「查看原因」或「查看忽略项」。正在使用、关联活跃会话或存在未知忽略项时，整棵工作树会受保护 |

顶部独占空间随筛选切换，不计入首页深度方案。产物按文件逐项确认，默认不勾选。栗子无法判断压缩包或测试结果是否还有其他副本。

<p align="center">
  <img src="docs/images/worktree.png" width="760" alt="工作树详情展示 AI 总结、本机证据、Git 改动和主要子目录">
</p>

> 截图均使用虚构的项目与容量数据。实际可回收空间取决于 APFS 共享块、快照和应用重新生成的缓存。

## 选择 AI 服务

栗子无需本地模型或 Python。默认只用文件系统和 Git 等本机规则，启动、扫描、归类和恢复均不触发模型请求。

![AI 服务设置，可选择 Codex、火山方舟或自定义 API](docs/images/providers.png)

| 选择 | 如何使用 |
| --- | --- |
| 火山方舟 | 填写方舟 API Key 和已开通的模型 ID 或推理接入点 ID |
| OpenAI Codex | 通过 OpenAI Responses API 调用，填写 OpenAI API Key 和可用的模型 ID。栗子不读取 Codex 的登录凭据 |
| 其他预设 | MiniMax 国内站与国际站、DeepSeek、阿里云百炼、OpenAI、Anthropic |
| 自定义 API | 可选择 Chat Completions、Responses 或 Anthropic Messages，支持基础地址和完整接口地址 |

点右上角齿轮，选服务、填模型与密钥。**测试连接** 使用固定示例。点 **当前窗口启用** 后，可在目标上点击 **AI 分析**，或在归类页点击 **分析本组**。批量总结需另外确认。测试与分析可能产生费用。

## 隐私与恢复

- **仅保存偏好。** 密钥仅保留在当前窗口，重启后需重新输入。切换服务或自定义网关时需要为对应服务提供密钥。
- **仅发送通用用途与容量区间。** 原始路径、文件名、会话、分支、文件内容、精确容量和进程信息保留在本机。历史 API 摘要可继续查看。模型无权移动文件。
- **确认后才移动。** 每项移动前重新核对目录身份、内容变化与进程占用。文件先进入废纸篓，原位置仍为空时可在「清理记录」尝试恢复。栗子不会自动清空废纸篓。

更多细节见[项目搜索路径、保护规则和 API 配置](docs/guide.md)。

## 从源码构建

在 Mac 上准备 Go 1.25 或更高版本及 Xcode 命令行工具。应用使用 Go、AppKit 和 WKWebView，前端资源随程序打包。

```sh
git clone https://github.com/XTeam-Wing/kuri.git
cd kuri
make run
```

| 命令 | 用途 |
| --- | --- |
| `make check` | 运行 Go 竞态测试、API 模拟测试、静态检查及脚本语法检查，需要 Node.js |
| `make app` | 构建当前架构的 `dist/Kuri.app` |
| `make package-macos ARCH=arm64` | 只打包 Apple 芯片版，Intel 版将参数改为 `amd64` |
| `make package-all` | 构建两个架构，安装包与校验文件集中在 `dist/release/` |

[macOS 工作流](.github/workflows/macos.yml) 在拉取请求、主分支推送和手动运行时测试并打包。维护者推送与 `assets/Info.plist` 版本一致的 `vX.Y.Z` 标签后，工作流会校验并发布同一次构建的四个安装包与 `SHA256SUMS`。

---

界面设计参考了 [Magpie](https://github.com/yetone/magpie)。栗子的松鼠图标和森林插画为本项目创作。
