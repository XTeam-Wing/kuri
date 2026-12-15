# Kuri 代码导览

从 [main.go](../main.go) 进入 [gui.Run](../internal/gui/app.go)。主线程负责 AppKit 窗口，Go 在回环地址上提供页面和 JSON 接口。窗口关闭时，服务与后台任务一起退出。

## 从一次自动清理读起

```mermaid
flowchart TD
  UI["WKWebView · auto/controller.js"] --> API["gui · api.go / routes.go"]
  API --> Plan["生成候选 · auto_plan.go"]
  Plan --> Review["整理审核清单 · auto_review.go"]
  Review --> Labels["assessment · 去标识与复核"]
  Labels --> Provider["provider · 模型接口"]
  Review --> UI
  UI -->|用户确认| Ticket["gui · permanent.go / force.go"]
  Ticket --> Files["removal · 文件身份与移除"]
  Ticket --> Engine["engine · 容器卷复核与移除"]
  Ticket --> History["gui · store.go"]
```

1. **扫描。** [scan.go](../internal/gui/scan.go) 让文件索引和容器统计并行工作。[state.go](../internal/gui/state.go) 分开提供本轮进度与上次结果。取消时恢复上次清单，过期任务无法覆盖新结果。
2. **生成清单。** [auto/controller.js](../internal/gui/assets/auto/controller.js) 调用 `/api/auto/plan`。[auto_plan.go](../internal/gui/auto_plan.go) 绑定候选与原始文件身份。[auto_review.go](../internal/gui/auto_review.go) 另外展示可手动核对的大项。展示行和可执行清单分开保存。
3. **评估。** 已配置 AI 时，`/api/auto/assess` 先处理预选项。[assessment](../internal/assessment) 把本机信息转成固定用途标签与统计区间，校验返回的顺序、分类和摘要。模型可取消预选，不能增加执行权限。
4. **执行。** 用户确认后，常规清单走 `/api/auto/delete`，手动强制项先走 [force.go](../internal/gui/force.go) 的独立预览。两种流程都要核对服务端清单与目标身份。[permanent.go](../internal/gui/permanent.go) 负责进度、停止和记录。可恢复的移动另走 [trash.go](../internal/gui/trash.go)。

## 改动从哪里开始

| 想改什么 | 从这些文件或包开始 |
| --- | --- |
| 本地接口、请求体限制、静态资源 | [routes.go](../internal/gui/routes.go) · [api.go](../internal/gui/api.go) · [server.go](../internal/gui/server.go) |
| 扫描规则、增量更新、磁盘占用 | [advice](../internal/advice) · [changes](../internal/changes) · [scan](../internal/scan) |
| 工作树来源、临时项识别 | [contextinfo](../internal/contextinfo) · [tempfiles](../internal/tempfiles) |
| 新模型服务、鉴权、模型列表 | [provider](../internal/provider) 管理网络协议，[provider_settings.go](../internal/gui/provider_settings.go) 管理本机偏好 |
| 推荐依据、摘要、可发送的字段 | [evidence.go](../internal/assessment/evidence.go) · [policy.go](../internal/assessment/policy.go) · [summary.go](../internal/assessment/summary.go) |
| Docker 和 Kiri 统计、卷身份 | [engine](../internal/engine) · [模拟引擎](../internal/engine/enginetest) |
| 文件指纹、挂载点、目录遍历 | [removal](../internal/removal) 区分常规目标与手动强制目标 |
| 原生窗口、访达与废纸篓 | [desktop](../internal/desktop) |
| 快照和清理记录 | [store.go](../internal/gui/store.go) · [recovery.go](../internal/gui/recovery.go) |

[前端入口](../internal/gui/assets/app.js) 组装页面和事件。`core/` 共享会话、请求、弹窗与格式化，`auto/` 管理自动清理，`scan/` 管理扫描明细，`cleanup/` 管理各类操作的确认流程，`pages/` 放归类、地图、记录和设置。直接使用 ES 模块，样式由 [index.html](../internal/gui/assets/index.html) 引入。生产资源由 Go 嵌入，测试数据单独放在 [testdata/ui](../internal/gui/testdata/ui)。

## 验证改动

- `make check` 运行静态检查、Go 竞态测试、脚本检查和 JS 模块链接检查。新增模块要从入口可达。
- `make check-ui` 在 Mac 上用两个尺寸的 WKWebView 加载真实页面和模拟接口，检查导航、缓存、混选预览、模型选择与 AI 评估。无需个人密钥。
- `make package-all OUT=build/verify` 在独立目录验证两种 Mac 架构的安装包。

## 参考

目录划分参考 Magpie 的 [启动入口](https://github.com/yetone/magpie/blob/80f486a9ffc83987885cf2a7d288ecb1d039641b/main.go)、[GUI 接口](https://github.com/yetone/magpie/blob/80f486a9ffc83987885cf2a7d288ecb1d039641b/internal/gui/api.go)、[资源嵌入](https://github.com/yetone/magpie/blob/80f486a9ffc83987885cf2a7d288ecb1d039641b/internal/gui/assets_embed.go) 和 [模型服务](https://github.com/yetone/magpie/tree/80f486a9ffc83987885cf2a7d288ecb1d039641b/internal/provider)。Kuri 保留自己的 AppKit 和 WKWebView 宿主，按磁盘整理流程划分业务包。
