<div align="center">
  <img src="internal/gui/assets/icon.png" width="104" height="104" alt="栗子松鼠">
  <h1>栗子 · Kuri</h1>
  <p><strong>给 Mac 开发者的磁盘清理工具</strong></p>
  <p>看清哪些目录占空间，哪些文件能重建，哪些工作还没提交。</p>
  <p>
    <a href="https://github.com/XTeam-Wing/kuri/actions/workflows/macos.yml"><img src="https://github.com/XTeam-Wing/kuri/actions/workflows/macos.yml/badge.svg" alt="macOS 构建状态"></a>
    <img src="https://img.shields.io/badge/macOS-13%2B-23242c?logo=apple" alt="macOS 13 及以上">
    <img src="https://img.shields.io/badge/Go-1.25%2B-087d99?logo=go&logoColor=white" alt="Go 1.25 及以上">
  </p>
  <p>
    <a href="https://github.com/XTeam-Wing/kuri/releases/latest">下载最新版</a> ·
    <a href="https://github.com/XTeam-Wing/kuri/releases/latest/download/Kuri-macOS-arm64.dmg">Apple 芯片版</a> ·
    <a href="https://github.com/XTeam-Wing/kuri/releases/latest/download/Kuri-macOS-amd64.dmg">Intel 版</a> ·
    <a href="docs/guide.md">使用指南</a> ·
    <a href="#从源码构建">从源码构建</a>
  </p>
</div>

![栗子在扫描过程中显示六类项目的数量与容量、当前步骤和磁盘用量](docs/images/scanning.png)

打开栗子，扫描时可以看到本轮各类项目的数量、占用和当前磁盘用量。统计完成后，界面会切换到审核清单。每一组都能看到**来自哪个项目或应用、做什么用、删掉有什么影响、独占多少空间**。来源不确定时会标明推测。截图中的项目和数字均为示例。

## 自动清理怎么用

1. **等扫描完成。** 栗子在本机核对应用缓存、工作树产物、临时目录和容器资源。可在右上角[选择 AI 服务](#选择-ai-服务)，让模型按批分析，省去逐项点击。
2. **选择范围。** 栗子先给出推荐，预选符合条件的缓存、编译产物和部分旧下载。其余 AI 说明可以继续生成。点「仅选推荐」可恢复推荐范围。即使推荐为零，也可以全选当前筛选范围内的常规项目，包括折叠组里的文件。
3. **一键清理。** 核对完整路径和清理代价，点红色「永久删除」确认。所有已选项都会列出，包括其他筛选下选中的文件。**不经过废纸篓，无法恢复。** 切换页面和查看清单不会删除文件。

![自动清理按来源和用途整理出待审核清单](docs/images/auto-review.png)

**删除整棵工作树**　在「自动清理」页面点目标行的「删除整树」，或在「手动删除」筛选里批量勾选。常规全选不会勾上整棵工作树。手动勾选的工作树可以与常规项目一起确认，树内文件不会重复计数。移除整棵附加工作树会丢失未提交、未跟踪和忽略文件，保留主仓库和分支。需要保留恢复机会时，请使用明确标注「移到废纸篓」的操作。

**切换页面**　五个标签页都复用本窗口已有结果。空间地图保留最近 16 个目录，切换回来会恢复位置。外部文件变化后可点「重新统计此目录」或「重新扫描」。

## 安装

打开苹果菜单 →「关于本机」查看芯片或处理器。选择下方对应的 DMG 即可直接下载[最新正式版](https://github.com/XTeam-Wing/kuri/releases/latest)。也可以查看[全部版本](https://github.com/XTeam-Wing/kuri/releases)。

| Mac | 拖拽安装 | 解压使用 |
| --- | --- | --- |
| Apple 芯片（M 系列） | [下载 DMG](https://github.com/XTeam-Wing/kuri/releases/latest/download/Kuri-macOS-arm64.dmg) | [下载 ZIP](https://github.com/XTeam-Wing/kuri/releases/latest/download/Kuri-macOS-arm64.zip) |
| Intel 处理器 | [下载 DMG](https://github.com/XTeam-Wing/kuri/releases/latest/download/Kuri-macOS-amd64.dmg) | [下载 ZIP](https://github.com/XTeam-Wing/kuri/releases/latest/download/Kuri-macOS-amd64.zip) |

打开 DMG 后，将 **Kuri.app** 拖到 **Applications**。当前构建使用临时签名，未经 Apple 公证，macOS 可能阻止首次打开。也可以在本机自行构建。可用 `shasum -a 256 文件名` 计算安装包校验值，与 [SHA256SUMS](https://github.com/XTeam-Wing/kuri/releases/latest/download/SHA256SUMS) 中对应文件的记录核对。

## 先看哪里值得整理

点「扫描明细」底部的 **清理建议**，可直接查看废纸篓记录、工作树产物、需单独确认的应用与依赖、临时目录以及 Docker。**清理记录** 会按文件身份核实哪些项目仍在废纸篓，并按移入时的独占空间排序。未登记的项目仅计数，已恢复或找不到的项目不计入。

**空间地图**按文件实际分配的空间绘制。点击色块逐层查看，切换到列表可按大小排序。遇到已识别的目录，点击「AI 总结」查看用途和移走后的影响。

![空间地图中的文件夹面积图、目录列表和独占空间](docs/images/map.png)

| 目标 | 栗子会检查什么 | 如何处理 |
| --- | --- | --- |
| Go、npm、浏览器、编辑器和 AI 工具缓存 | 重建条件、更新时间、目录结构 | 预览稳妥或深度方案 |
| 模型、开发运行时和共享依赖 | 离线依赖、独占空间、目录身份 | 保留建议与手动操作分开，支持单独核对 |
| 临时工作目录 | 所属用户、文件类型、同批修改时间 | 空目录和部分旧产物可批量核对，其他符合条件的目录单独确认 |
| 项目里的 `node_modules` | Git 忽略规则、依赖清单、锁文件、独占空间 | 符合条件才会进入深度方案 |
| Codex 和其他 Git 工作树 | 本地分支、提交、改动、忽略项、关联会话 | 单独整理产物，或逐棵核对整树 |
| Docker / Kiri | 旧镜像、容器写入层、构建缓存和数据卷 | 可单独核对并删除具名卷，汇总项和宿主虚拟磁盘单独统计 |

**稳妥方案**只选择至少七天未改动的低风险缓存。**深度方案**还会列出近期可重建缓存，以及至少七天未改动、独占空间达到 10 MB 的项目依赖。两种方案都先显示清单，允许逐项移出。

## 建议保留的项目也能手动移除吗？

可以。打开「扫描明细 → AI 工具」，按占用排序。标有「手动移除」的项目有两个独立入口。

- **AI 分析** 先在本机核对目录，再由你启用的 API 解释用途和移除影响。未配置时会打开服务设置，普通详情和手动移除始终可用。
- **手动移除** 直接进入核对页。确认范围和路径，输入完整目录名后才能移至废纸篓。ModelScope 可以按模型选择，也可以移走整个模型库。先核对训练或开发任务是否还依赖这些文件。

「自动清理」中的 **手动删除** 筛选也会列出可手动移除的工作树、缓存、依赖和本地卷。「扫描明细」中可点列表左侧的复选框，再点 **强制删除**。确认页显示完整路径、占用和风险。若同时选择了工作树及其依赖目录，只处理上级目录一次。强制删除和移到废纸篓是两个独立入口。

![强制删除工作树前显示路径、分支和未提交改动](docs/images/force-review.png)

## 一次看清成批出现的目录

打开 **AI 归类**。代码目录按本地 Git 登记关联到主仓库，显示分支、不同提交数、未提交改动和可核对的产物。前缀相似的目录可能分别在做不同的工作。

![按仓库查看工作树和各自的整理方式](docs/images/organize-code.png)

「临时文件」分别统计 `/tmp` 和当前用户的临时目录。可按用途、来源或前缀查找，用「单独确认」筛出需要逐项决定的工作目录。空目录数量很多时，先看独占字节再决定是否值得整理。

![按来源和用途筛选临时文件并预览所选项](docs/images/organize-temp.png)

## 看懂每一棵工作树

在「扫描明细 → 工作树」中选择「只看 Codex」。项目详情会列出用途依据、最近关联活动、未提交的改动和占用最大的子目录。通过分支或产物判断的用途标为「推测」，证据不足时标为「待确认」。

| 你想做什么 | 在「工作树」中操作 |
| --- | --- |
| 代码还在改，想先腾出空间 | 点「可整理产物」，再点某一行的「整理产物」。只勾选已核对的日志、安装包、压缩包或测试记录，保留工作树和代码 |
| 已经完成开发，想移走整个目录 | 点「可核对整树」。栗子先检查本地合入状态、忽略项和会话状态，移动前再次核对，保留分支 |
| 确认为什么不能移动 | 点「查看原因」或「查看忽略项」。关联活跃会话或存在未知忽略项时，普通移动会受限，可手动核对强制删除范围 |

顶部独占空间随筛选切换，不计入扫描明细的深度方案。这里的产物列表默认不勾选。栗子无法判断压缩包或测试结果是否还有其他副本。

<p align="center">
  <img src="docs/images/worktree.png" width="760" alt="工作树详情展示 AI 总结、本机证据、Git 改动和主要子目录">
</p>

> 截图均使用虚构的项目与容量数据。实际可回收空间取决于 APFS 共享块、快照和应用重新生成的缓存。

## 选择 AI 服务

栗子无需本地模型或 Python。默认使用本机规则，只有在当前窗口主动启用后才会调用所选 API。

1. 点右上角齿轮，选择服务。使用自定义网关时，先核对协议和地址。
2. **输入 API Key**，按回车或点击 **获取模型**。这一步只查询列表，不发起推理。
3. **选择模型**。栗子不会替你预选。列表较长时可按名称或 ID 搜索。
4. 点 **启用并自动分析**。当前清单和本窗口后续扫描会按批请求模型，每次扫描可能产生多次费用。选 **仅手动调用** 时，点击「AI 分析」或「分析本组」才会分析对应目标。

![API Key 输入后选择模型的示例](docs/images/providers.png)

| 选择 | 如何使用 |
| --- | --- |
| 火山方舟 | 从列表选择基础模型，或点「填写接入点 ID」输入专用的 ep-… ID |
| OpenAI Codex | 使用 OpenAI API Key，从账号可见列表中选择支持 Responses 的模型。栗子不读取 Codex 登录凭据 |
| 其他预设 | MiniMax 国内站与国际站、DeepSeek、阿里云百炼、OpenAI、Anthropic |
| 自定义 API | 可选择 Chat Completions、Responses 或 Anthropic Messages，支持基础地址和完整接口地址 |

服务不提供模型列表或无列举权限时，可以手动填写模型 ID。标为「参考选项」的模型未经账号验证。测试连接使用固定示例，测试和分析可能计费。

## 隐私与恢复

- **仅保存偏好。** 密钥和获取到的模型列表只保留在当前窗口。更换密钥、服务或自定义地址后需要重新获取列表并选择模型。
- **发送去标识的判断依据。** 只用固定类别和区间描述用途、来源、文件类型与数量、修改间隔、同类文件分布、Git 状态、审核范围、重建成本和空间指标等。项目和文件名、路径、会话、分支、进程名、文件内容、精确时间及容量留在本机。模型可将推荐改为需复核，不能扩大删除范围。
- **区分两种操作。** 自动清理、强制删除在确认后永久删除。其他入口移到废纸篓的项目可在「清理记录」尝试恢复。栗子不会清空废纸篓。删除前会再次检查身份和文件变化。栗子不再检查进程占用，已打开的文件可能等到程序关闭后才释放空间。

更多细节见[项目搜索路径、保护规则和 API 配置](docs/guide.md)。

## 从源码构建

在 Mac 上准备 Go 1.25 或更高版本及 Xcode 命令行工具。应用使用 Go、AppKit 和 WKWebView，前端资源随程序打包。开发者可以从[代码导览](docs/architecture.md)跟读一次自动清理的完整流程。

```sh
git clone https://github.com/XTeam-Wing/kuri.git
cd kuri
make run
```

| 命令 | 用途 |
| --- | --- |
| `make check` | 运行 Go 竞态测试、模拟接口、静态检查及前端模块链接检查，建议使用 Node.js 22 或更高版本 |
| `make check-ui` | 用 WKWebView 离线验证两个窗口尺寸下的导航、缓存、清单预览与模型选择 |
| `make app` | 构建当前架构的 `dist/Kuri.app` |
| `make package-macos ARCH=arm64` | 只打包 Apple 芯片版，Intel 版将参数改为 `amd64` |
| `make package-all` | 构建两个架构，安装包与校验文件集中在 `dist/release/` |

[macOS 工作流](.github/workflows/macos.yml) 会先运行测试，再构建并验证两种架构的安装包。推送到 `master` 后，工作流读取 `assets/Info.plist` 的 `CFBundleShortVersionString`，自动创建对应的 `vX.Y.Z` 标签和正式版。四个安装包和 `SHA256SUMS` 全部上传后才公开。同版构建不覆盖已发布的安装包。修复和小改动只递增补丁号（如 `0.7.0 → 0.7.1`），有较大功能更新时再调整次版本号。拉取请求只测试和构建。

[Actions](https://github.com/XTeam-Wing/kuri/actions/workflows/macos.yml) 保留每次构建的测试包 14 天。若发布中断，重新运行失败的任务可以继续该提交的上传。也可以在 `master` 手动运行工作流，或推送与应用版本匹配的版本标签。

---

界面设计和代码组织参考了 [Magpie](https://github.com/yetone/magpie)。栗子的松鼠图标和森林插画为本项目创作。
