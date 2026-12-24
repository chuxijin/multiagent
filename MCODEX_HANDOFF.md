# mcodex 项目交接与目标说明（AI 接力指南）

## 当前项目约定（2026-12-17）

本文件 `MCODEX_HANDOFF.md` 是 mcodex 项目目标、产品决策、版本规则、上游合并约束和当前进度的唯一项目级约定文档。上游 `CONTRIBUTING.md` 继续作为通用贡献指南；涉及 mcodex 定制目标时，以本文件和用户在当前会话确认的决定为准。每次重要迭代或上游合并完成后，应更新本文件，避免继续依赖过时的交接描述。

### 产品范围
- 产品为 **MultiAgent**，网关称 **MCG**；AGY、Codex、OpenCode 是三种相互隔离的引擎。保持原 AGY 能力和上游行为，同时维护 Codex 与 OpenCode 适配。
- **Android 原生客户端是当前首要使用与验收平台**。Web 只维护必要的配套能力，不作为近期主验收目标；当前没有 iOS 构建环境，不安排 iOS 发包。
- 本地化按用户已确认的个人使用范围保留简体中文应用资源。上游合并时不要恢复已移除的其他应用语言资源。

### MCG 项目、MCG 网关与 MGY 网关的关系（必须先读）
- **本仓库 `mcodex` 就是 MultiAgent/MCG 项目**。这里的源码、功能修改和构建产物以 MCG 为准；本项目不是官方 Multigravity 仓库。
- **MCG** 是本项目的魔改网关运行实例：可执行文件为 `mcg.exe`，Windows 计划任务为 `MCGGateway`，数据目录为 `C:\Users\19396\.multiagent`，默认监听端口为 `58910`。
- **MGY** 是上游 Multigravity 的官方网关运行实例：可执行文件为 `mgy.exe`，Windows 计划任务为 `MultigravityGateway`，数据目录为 `C:\Users\19396\.multigravity`，默认监听端口为 `58900`。
- 两个实例是**独立进程、独立配置、独立网关 ID、独立配对设备和独立日志**。它们可能连接同一台电脑上的 Antigravity 上游服务，但一个实例的代码、配置或配对状态不会自动同步到另一个实例。
- 当前电脑可以同时运行 MGY 和 MCG。排查或部署时必须先确认目标：
  - 修改并测试本项目功能，默认构建和部署到 **MCG / `mcg.exe` / `58910`**。
  - iOS 当前没有本地 Xcode 构建环境，iOS 端需要连接电脑上的 **MGY / `58900`**。如果用户要求让 iOS 也使用本项目的新功能，必须明确把本项目构建结果部署到 MGY 目标，并先备份 MGY 原二进制；不能只更新 MCG 后声称 iOS 已更新。
  - 用户说“修改 MCG”时，通常指本仓库的 MultiAgent/MCG 源码与 MCG 产物，不等于官方 MGY 安装目录。任何把构建结果复制到 MGY 的操作都必须在回执中单独说明。
- **2026-12-22 当前状态记录**：本项目构建结果已部署到 MCG（`mcg.exe`，版本 `1.3.8`），MCG 端口 `58910` 的 Codex 状态已确认在线。此前曾误将同一构建结果替换到 MGY（`mgy.exe`）；MGY 原文件已保留备份 `C:\Users\19396\.local\bin\mgy.exe.backup-20261222-193036`。在恢复 MGY 原版或继续让 MGY 使用本项目构建前，必须先与用户确认目标。

### 版本规则（强制）
- 所有由本项目发布或展示的 **Android 客户端版本名/版本码、网关默认版本、Windows MCG 构建参数和安装包版本标识**，必须与当前集成的上游 `upstream/main` 版本完全一致。以被集成上游提交中的 Android `versionName`、`versionCode` 及网关版本定义为准，并核对它们彼此同步。
- 只增加 MultiAgent/MCG 功能、改品牌、构建、安装或提交代码，**都不能自行递增版本号或版本码**；不得另造 `1.3.7`、`-mcg` 等本地版本。尚未合并上游的新版本时，继续使用当前集成基线的上游版本。合并新上游版本后，才随上游值一起更新。
- 构建 Windows MCG 时，`package-mcg-windows.ps1 -Version` 必须传入上述上游版本，不使用任意自增值或 `dev` 作为发布标识。桌面端版本卡片展示实际检测到的宿主软件版本，不能伪装成网关版本。
- 新建里程碑提交、修复或功能分支不构成发版，不触碰版本字段。提交前检查 Android 与网关版本同步测试，并核对最终产物展示值。

### 上游拉取与合并规则（强制）
- 上游为 `GHSaiMo/antigravity-mobile` 的 `upstream/main`。先 `git fetch upstream` 并记录本地 HEAD、上游目标提交、上游版本和本地未提交状态；重要合并前保留可恢复的分支/提交快照。
- 使用合并方式整合上游，不用 `reset --hard`、强制覆盖或整目录回拷来替代合并。逐项解决冲突，既保留上游新能力，也保留 MultiAgent 品牌、AGY/Codex/OpenCode 隔离、Android 适配、MCG 安装与配置隔离等已有功能。
- 合并后按功能清单复核关键入口、引擎选路、Android 请求/事件流、构建和安装脚本；运行适用的 Go 测试、Android 构建和平台打包/状态检查。测试失败要记录并与上游基线区分，不能把未验证的能力标成完成。
- 不覆盖或提交用户本地配置、密钥、签名材料、Firebase 配置和未跟踪个人文件；提交前检查 `git status` 与暂存区，确保只包含本次明确要交付的文件。
- 合并完成后更新本文件中的基线提交、版本、已验证能力和待办，再创建描述清晰的提交。未经用户要求，不推送远端或发布 Release。

## 最近同步（2026-12-24）

- 已合并上游正式标签 `v1.3.9`：标签对象 `11cbd5308ef7880343d23d37231b26aaa8a01ae4`，发布提交 `1ecb41a9f3e03f0f38f6b875f24a9f8523e3e9d7`，本地合并提交 `fc52e3ee073cf28ff0f0ccbd92bddc667e32ebed`，合并前检查点 `37a97667453af71b34ee8985dd3eb15f157d766e`。
- Android `versionName=1.3.9`、`versionCode=109`；网关默认版本 `1.3.9`。E2EE 中继请求与响应上限均保留 `128 << 20`。
- 2026-12-24 用户要求验证、重建、重启本机 MCG 并发布到自有仓库，供手机应用内更新。发布源为 `chuxijin/multiagent`；其 `main` 使用独立源码快照历史，后续发布应保留该历史并快进更新，不强推。本地开发分支继续保留上游合并历史。发布快照提交须注明对应本地源码提交。
- 已以 `scripts/package-mcg-windows.ps1 -Version 1.3.9` 构建并部署本机 MCG，`/healthz` 为 `ok / 1.3.9`，`/gateway/status` 为 `connected / 1.3.9`，连接 Antigravity `2.43.0`。仅重启 `MCGGateway`，未重启或替换 MGY、Antigravity、language server。
- 部署前备份：`C:\Users\19396\AppData\Local\Programs\Multiagent\mcg.exe.backup-20261224-094152`。已部署 EXE SHA-256：`7aa59e70b95d3b2f077a74057e303b574d8332fdc6a9ccb03cc4b58b9fa202eb`。
- 自有 1.3.8 Release APK 签名证书 SHA-256 已由 apksigner 核验为 `c1d550eb639265e303b00634feafffa5fb0f7e8b3c800018b3b01bf5775a80d8`，与 Android 更新器和发布流程的固定值一致。手机未连接 ADB，不能据此认定手机当前安装包的签名或端到端更新已通过。
- 继承合并阶段验证：`go test ./internal/e2ee` 通过；19 份 Web i18n JSON/gzip 一致性通过。`go test ./cmd/gateway ./internal/proxy` 失败项仍在，详见本次发布说明；不得声称全量测试通过或无改动重复运行已成功用例。Cockpit 集成测试曾进入停止本机 Antigravity 的路径，后续需先隔离测试环境再执行。
- 本次发布流程增加草稿选项，Android 仅增加更新解析器及安装包安全校验定向单测；Windows Release 改为独立 MCG 安装包。发布前先核对新 APK 包名、版本码、签名和 checksums，再将草稿设为正式最新版。源码快照提交使用 `[skip ci]`，避免未经同意触发全仓回归；手动发布流程单独执行。
- 发布准备发现根目录 `google-services (2).json` 已在旧开发提交及自有仓库 1.3.8 快照中受版本控制。本次取消跟踪并扩展忽略规则，本地文件保留；未重写远端历史，旧提交仍含该 Firebase 客户端配置。
- 1.3.9 首次 GitHub Actions 草稿构建中，Windows/Linux/macOS 均通过；Android Kotlin 编译在 CI runner 上因并行 Gradle/Kotlin daemon 内存压力 OOM，未生成 APK，发布任务按条件跳过，远端仍停留在 1.3.8。工作流已改为单 worker、Kotlin 编译器进程内运行后再定向重试；不能把首次失败归因于测试断言。

## 历史同步（2026-12-18）
- 本次上游合并提交为 `c0a77a36`，目标 `upstream/main` 提交 `f1af782bb7441dae609bc6f3533438ad1e968ca1`，上游标签 `v1.3.7-beta.4`。Android `versionName=1.3.7-beta.4`、`versionCode=95`，MCG 默认版本为 `1.3.7-beta.4`；本地功能未自行递增版本。
- 本次合并保留 MultiAgent 品牌、AGY/Codex/OpenCode 隔离和 Android 定制，并接入上游更新。备份分支为 `codex/backup-before-upstream-beta4-20261218`。合并前恢复的本地功能改动已在 2026-12-18 经用户要求分批提交；当前分支相对 `upstream/main` ahead 14，未经用户要求不推送。
- `google-services (2).json` 是本机未跟踪 Firebase 配置，禁止提交；保持为未跟踪文件。
- 验证：Windows 定向测试 `go test ./internal/proxy ./internal/codex ./internal/opencode` 中 Codex 和 OpenCode 包通过；Proxy 包当时有两个失败，其中模型目录夹具问题已更新为固定模型种子，`TestOpenCodeDeleteConversationCallsNativeDeleteEndpoint` 仍需后续确认。Android `:app:assembleDirectDebug :app:testDirectDebugUnitTest --offline` 通过。
- 已将版本为 `1.3.7-beta.4`、`versionCode=95` 的 Direct Debug APK 覆盖安装至无线连接的 Android 设备并启动，保留原应用数据。已重建并替换 Windows MCG，保留安装目录配置和旧二进制备份；`/healthz` 返回 `status=ok`、`version=1.3.7-beta.4`。
- 2026-12-18 排查 Android 桌面更新未提示：Windows MCG 本机 `/gateway/desktop/update` 实测返回 Antigravity `2.41.1 → 2.41.3`、`updateAvailable=true`，服务端检查可用。Android“刷新”原先没有给该接口传 `refresh=1`，现已补上强制刷新远程 manifest；Direct Debug APK 已重新构建、单测通过并覆盖安装到无线连接的手机，保留应用数据。
- Codex Desktop 是 Microsoft Store 签名包（本机 `OpenAI.Codex` 版本 `26.1215.2850.0`），本机 winget 未将这个 Store 包识别为可管理的安装项；桌面更新应留给 Store，MCG 仅提供跳转 Store 更新页的入口，不能自行下载/替换 WindowsApps 内容。OpenCode Desktop 官方更新检查与安装流程已接入 MCG：下载官方安装包、校验 SHA-512 与 Windows 发布者签名后，经用户确认在电脑上启动安装程序，并通过任务状态反馈进度；不静默安装。
- OpenCode 版本检测已修正为优先读取与实际安装目录匹配的卸载注册表 `DisplayVersion`，避免 EXE 资源中的 `ProductVersion/FileVersion`（本机曾显示 `1.1.1`）覆盖安装器版本 `2.6.1`。
- 2026-12-18 增加 Codex/OpenCode 原生斜杠命令与技能适配：Codex `/compact`、`/review` 使用 app-server 原生 RPC，Codex 技能使用原生 skill 输入；OpenCode 命令/技能使用原生执行接口，失效项不会退化为普通提示词。两边在线列表和代表性模拟调用已核验。
- 2026-12-18 引擎选择器展示桌面连接状态：名称旁同行显示在线/离线，分别绿色/红色，状态检查或启动时显示加载环；离线引擎经确认连接后才切换。
- 本轮构建：`go build ./...`、Windows `cmd/gateway` 构建、Android `:app:assembleDirectDebug`、`:app:assemblePlayDebug`、`:app:compileDirectReleaseKotlin` 和 `:app:compilePlayReleaseKotlin` 均通过。Play Review 依赖经用户同意联网解析后已缓存。先前 Play 并行编译因内存不足失败，停止旧 Gradle Daemon 后以 `--no-daemon --max-workers=1 -Pkotlin.compiler.execution.strategy=in-process` 串行构建通过。Android 构建有现存 Gradle 弃用/源代码警告；未生成 Release APK/AAB，因为本机没有 Direct 或 Play Release 签名配置。
- 2026-12-18 本地功能提交：`9296e6ea`（Codex/OpenCode 原生斜杠命令与技能）、`2dae3a32`（桌面引擎启动及 OpenCode 更新）、`00625345`（Android Codex MCP/技能）、`512479e8`（OpenCode 上下文用量与耗时）、`a24ca996`（稳定 RPC 契约测试模型夹具）；未推送。Firebase 本机配置文件按项目约定排除。
- Android 真机功能回归仍待用户测试：刷新后确认 Antigravity `2.41.3` 更新提示、引擎切换、消息/事件流、通知、Codex 消息收发与 OpenCode 工具面板。没有 iOS 构建环境，本轮不做 iOS 发包。
- 2026-12-17 对 Codex 手机发送的活动写入者竞态增加了 app-server 原生 `thread/read` + `turn/steer` 恢复，并部署到本机 Windows MCG。手机真机发送闭环仍待用户复测；不能仅凭 HTTP 接受响应认定桌面端已收到。
- 2026-12-17 验证 Desktop 自带 `codex.exe app-server --listen ws://127.0.0.1:<port>` 可由 MCG 原有 JSON-RPC 适配层只读连接并读取会话/项目。`DiscoverEndpoint` 已增加读取 `CODEX_APP_SERVER_WS_URL`（优先级低于 `MCODEX_DESKTOP_APP_SERVER_URL`）；尚未验证 Windows Desktop GUI 重启后会否使用同一 endpoint，也未验 `codex_app` 插件工具，因此仍不能标记桌面/手机实时共享闭环完成。
- 合并前备份分支：`codex/backup-before-upstream-20261216`；完整工作区快照 stash 提交：`b0697467aa4a23f87eabd3a4f2324877e1999b17`（包含未跟踪文件）。不要重复 apply 该快照。
- 当前旧版功能勾选项和文件行号是历史审计记录，特别是“仅修改 6 个文件”“Android 尚未适配”等文字已过时。进行后续开发前先按当前代码复核；完成实测后及时修正对应状态。

## 1. 项目终极目标
在开源项目 **[GHSaiMo/antigravity-mobile](https://github.com/GHSaiMo/antigravity-mobile)**（Multigravity / `mgy`）的基础上，打造一个统一的移动端/网页端遥控网关，隔离接入 **Antigravity、OpenAI Codex 与 OpenCode** 三种本地引擎：

1. **一套网关 + 一套手机页面，隔离操控多个本地 AI 编程引擎**：
   - 在首页顶部提供 **`AGY` | `Codex` | `OpenCode`** 独立切换入口（通过引擎标识隔离），各引擎的会话、模型、权限、工具、后台任务和设置互不串线。
   - **接口归属边界**：引擎原生数据与操作先由对应引擎适配器调用，再映射到 MCG 共享网关契约；由 MCG 自身管理的通用功能（例如宿主机/桌面端版本与更新、MCG 网关自更新、应用级设置）直接走 MCG 共享处理器，不依赖或复制到任何引擎适配器。新增路由时先判断接口归属，避免引擎适配器的兜底处理器抢占 MCG 通用接口。
   - **Antigravity 模式**：100% 保留原版 `mgy` 的所有能力与体验，零破坏。
   - **Codex 模式**：保持上游 `/gateway/*` HTTP/WebSocket 接口不变，在 `internal/codex` 与 `internal/proxy/codex_*.go` 适配 Codex app-server 的 JSON-RPC 数据。目标是让 MCG 与 Codex Desktop 通过 `CODEX_APP_SERVER_WS_URL` 指向同一个本机 WebSocket app-server，从而共享会话和实时事件；**不连接独立 CLI 实例作为替代 Desktop 的后端**。该 Desktop 共享接入目前属于需按 Desktop 版本验证的兼容方式，不能仅凭网关握手通过就标记端到端完成。
2. **低侵入、可长期跟踪合并上游更新**：
   - 当前分支 `mcodex` 追踪 `upstream/main`（`GHSaiMo/antigravity-mobile`）。
   - **铁律**：不删原版文件、不重命名 Go 模块；引擎适配优先独立封装，对上游文件做必要且可追踪的最小改动。改动规模随上游演进，以每次差异审查为准，不使用固定文件数/行数作为目标。
3. **终端形态与平台边界（重要决策）**：
   - **桌面/电脑端**：直接使用内置 Web 页面。
   - **手机端**：近期以原生 Android（`android/`，Kotlin + Jetpack Compose）为主要开发、使用与验收平台。Web 端暂不作为重点；当前没有 macOS/Xcode 环境，不安排 iOS 构建与发包。
   - **本机已有 Android 编译环境**（见 `D:\README-磁盘目录规划.md`）：JDK 在 `D:\100_Work\110_Development\111_Environments\030_Java`，Android SDK 在 `D:\100_Work\110_Development\111_Environments\050_Mobile\Android`，Gradle 缓存在 `E:\700_Cache\710_Packages\gradle`。
4. **最终部署形态**：
   - 先把 Go 网关与原生 Android 端在本地/局域网打磨完善，后续通过仓库自带的 `cmd/relay`（BYO-Relay 零知识 E2EE 中继）部署到自有公网 VPS，实现外网 Android App 安全直连。

---

## 2. 本地开发环境与运行方式
- **工作区**：`D:\100_Work\110_Development\112_Projects\mcodex`（只读对照目录：`reference/antigravity-mobile`，已加入 `.git/info/exclude`）
- **Go 工具链**（遵循 `D:\README-磁盘目录规划.md`）：
  - `GOROOT`: `D:\100_Work\110_Development\111_Environments\090_Go\go`（Go 1.27.5）
  - `GOPATH`: `E:\700_Cache\710_Packages\go`
  - `GOCACHE`: `E:\700_Cache\710_Packages\go\build-cache`
- **Codex 环境**：PATH 上另有 `codex-cli 0.177.4`；WindowsApps `Codex Desktop` 当前自带 `codex-cli 0.178.0-alpha.5`。网关应连接 Desktop 实际采用的共享 app-server WebSocket；不可把 PATH 上独立 CLI 启动的服务当作 Desktop 连接已完成。
- **编译与本地启动（测试端口 58910，关闭公网隧道）**：
  ```powershell
  go build -o bin/mcodex.exe ./cmd/gateway
  $env:MULTIGRAVITY_PORT='58910'
  $env:MULTIGRAVITY_DATA_DIR='D:\900_Temp\mcodex-data'
  $env:CF_TUNNEL_ENABLED='0'
  $env:MGY_RELAY_ENABLED='0'
  $env:APNS_ENABLED='0'
  .\bin\mcodex.exe
  ```
- **导出 Codex 最新协议 TS 定义（排查 RPC 字段时用）**：
  `codex app-server generate-ts --out <dir>`

---

## 3. 代码结构与已改动清单

### 新增独立文件（Codex 核心）
- `internal/codex/types.go`：Codex `app-server` JSON-RPC 2.0 协议模型（`ThreadSummary`, `Turn`, `ThreadItem`, `ModelInfo`, `TokenUsageBreakdown`, `PendingApproval`）。
- `internal/codex/discover.go`：优先读取 MCG 显式 WebSocket 地址或 Desktop/MCG 共用的 `CODEX_APP_SERVER_WS_URL`，再扫描由 Codex Desktop 所有的 WebSocket app-server 进程；不自动回退到独立 CLI。
- `internal/codex/client.go`：持久 WebSocket JSON-RPC 2.0 客户端，支持自动重连、`ForceReconnect()`、流式 delta 缓冲、`thread/tokenUsage/updated` 捕获、服务端审批请求（`ServerRequest`）拦截与 `RespondApproval`。
- `internal/proxy/codex_backend.go`：核心路由分发与协议适配（会话列表+去重+缓存、9 类 item 投影到 `CORTEX_STEP_TYPE_*`、本地视频/文档尖括号超链接转 `file:///`、用户消息附件清洗、两级思考档位模型目录与透传、WebSocket `/gateway/events` 与 `paged=1` 尾部 120 步分页 `/gateway/cascade/stream`、增量 `delta` 更新、斜杠技能 `$Skill` 发送、未适配 `/gateway/*` 路由 fail-closed 隔离）。
- `internal/proxy/codex_tools.go`：右上角「工具与任务」5-Tab 适配（MCP `mcpServerStatus/list` + `config.toml`、技能 `skills/list`、记忆 `~/.codex/AGENTS.md` & `memories/`、插件 `plugin/installed`、定时 `~/.codex/automations/`、Hooks `hooks/list`、活跃后台任务）、全局/单会话权限模式（映射 `approvalPolicy` + `sandboxPolicy`）、Changes 行级 Diff、复用 `git_actions.go` 的本机 Git 状态/提交/推送、rollout `.jsonl` 步数计数与后台并发预热、`contextMeter` 上下文 Token 水位圆环、`/gateway/rescan`。
- `web/js/engine_switcher.js`：前端 AGY/Codex/OpenCode 引擎切换入口和按引擎隔离状态的适配（具体覆盖范围以当前实现为准）。

### 上游文件改动审查
- 上述 Codex 文件清单用于说明主要模块职责，不是完整差异清单。
- 上游会持续重构和拆分文件。不要把某个历史提交的文件数、行数、文件布局或旧行号当成当前状态；每次合并/提交都以 `git diff upstream/main...HEAD` 和当前代码复核为准。

---

## 4. 当前能力与待验证清单（接手后先对照当前代码复核）

### 已实现（真机闭环状态另行标注）
- [x] AGY、Codex、OpenCode 引擎切换及各引擎主要界面/请求适配
- [x] Codex 会话列表读取、去重、rollout/后台预热真实步数（无 0 步）
- [x] 会话历史渲染（9 类 item、错误原文展示、本地 `.md`/`.mp4`/图片 `file:///` 预览播放、用户消息附件清洗）
- [x] `paged=1` 尾部 120 步分页 + `/gateway/cascade/steps` 向上平滑翻页 + 过滤无关线程噪声
- [x] 模型两级选档（先选模型家族，再选 Low/Medium/High/XHigh/Max 思考档位）及 `effort` 透传
- [x] 顶部上下文 Token 水位圆环 & 缓存命中率审计（支持实时通知 + 历史 rollout 解析）
- [x] 右上角「工具与任务」5-Tab（MCP / 技能&记忆 / 插件 / 定时 / 任务）+ 长按权限模式切换 + Changes Diff + 本机 Git
- [x] 设置页 Codex 适配与 `/gateway/rescan` 重嗅探

### 尚未实测闭环或仍需补齐
1. **真实交互全流程真机/端到端实测**：
   - 近期重点确认手机发出的 Codex 文本能否到达电脑端。网关已通过 `thread/resume` 后使用 `turn/start` / `turn/steer`；对“already has an active writer”增加短暂 `thread/read` + `turn/steer` 恢复。代码级测试通过，但部署后的手机真机消息闭环仍待用户复测。
   - 后续再完整验收**新建会话 → 发消息 → 流式吐字 → 命令/文件审批 → 手机允许/拒绝 → 中途停止 → 运行中插话**。
   - 核查审批卡片的详细参数对齐：目前 `pendingInteraction` 统一映射成 `run_command`，需按 Codex 三类 `ServerRequest`（`item/commandExecution/requestApproval`、`item/fileChange/requestApproval`、`item/tool/requestUserInput` 多选问答）精细映射，确保文件修改 Diff 审批和多选题问答卡片完全可用。
2. **多模态附件与图片发送给 Codex**：
   - 当前已有 `media` 图片与 `mediaAttachmentIds` 的基础映射；需要在 Android 真机检查纯图、图文、普通文件、本地图片引用和重试去重，不把代码映射等同于端到端通过。
3. **计划卡片（Plan / `turn/plan/updated`）与子代理/上下文搜索**：
   - 接入 Codex 的 `turn/plan/updated` → 前端步骤计划卡（`StepPlanItem`）；
   - 接入 `fuzzyFileSearch` → 输入框 `@` 文件提及（`/gateway/context/mentions`）与搜索；
   - 接入 `thread/read` 搜索 → 首页会话全文搜索（`SearchConversations`）。
4. **交互式终端（`/gateway/terminals` / `command/exec`）**：
   - 「工具与任务 → 任务」Tab 里的交互式终端目前仍返回空，可对接 Codex 的 `command/exec` + `command/exec/write` + `command/exec/resize` + `command/exec/terminate`。
5. **官方 ChatGPT 登录用户的 Codex 5h/周额度条**：
   - 当前环境是自定义 API Provider，若后续用户切回官方 ChatGPT 账号登录，需将 `account/rateLimits/read` 返回的 5h/周窗口映射到前端顶部额度条显示。
6. **通知推送 & 公网自建中继部署（最终上线阶段）**：
   - 把 Codex 的任务完成/待审批事件接入 `internal/notifier`（支持手机锁屏/推送提醒）；
   - 交叉编译 `cmd/relay` 到用户的 Linux 公网 VPS（参考 `docs/self_hosted_relay_guide.md`），配置 Caddy + BYO-Relay，完成外网 E2EE 扫码实测。
7. **原生 Android 客户端回归（`android/`，当前首要平台）**：
   - Android 已有多引擎相关适配；不要再把“Android 尚未适配”作为现状。用当前手机逐项验证引擎切换后会话/模型/事件流不串线、Codex 消息收发与附件、OpenCode 原生工具与任务面板、设置及通知行为。Web 与 iOS 不作为本阶段主要验收范围。
8. **修改前端代码时的硬性提醒**：
   - 每次修改 `web/` 下任意 JS/CSS 文件，**必须同步递增 `web/index.html` 的 `?v=` 查询参数以及 `web/sw.js` 的 `CACHE_NAME` 和 `ASSETS` 清单**，否则 PWA 的 Cache-First Service Worker 会一直加载旧文件！
