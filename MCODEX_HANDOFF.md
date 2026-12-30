# MultiAgent (mcodex / MCG) 项目约定与当前进度

> 本文件替代冗长的历史交接流水账，仅保留项目硬约束、当前基线、未提交改动与待办。

## 1. 项目定位与平台边界

- 基于开源仓库 `GHSaiMo/antigravity-mobile` 独立维护的分支（MultiAgent / **MCG**），隔离接入 **`AGY` | `Codex` | `OpenCode`** 三种引擎；保持 AGY 原有行为零破坏。
- **Android 原生客户端**（`android/`）为当前首要验收平台；仅保留简体中文资源；Web 仅维护配套能力；当前无 iOS 构建环境，不安排 iOS 发包。
- **实例隔离（勿混淆）**：
  - **MCG**（本项目）：`mcg.exe`，端口 `58910`，数据目录 `%USERPROFILE%\.multiagent`，计划任务 `MCGGateway`。默认构建/部署目标。
  - **MGY**（上游原版）：`mgy.exe`，端口 `58900`，数据目录 `%USERPROFILE%\.multigravity`，计划任务 `MultigravityGateway`。未经确认不要覆盖 MGY。

## 2. 必须遵守的规则

1. **版本同步上游**：Android `versionName` / `versionCode`、网关默认版本、`package-mcg-windows.ps1 -Version` 须与当前集成的 `upstream/main` 完全一致，禁止自增版本号。
2. **上游合并方式**：追踪 `upstream/main`，用 `git merge` 整合，禁止 `reset --hard` 或整目录覆盖；引擎适配优先独立封装，接口归属清晰（通用能力放 MCG 共享处理器，勿塞进单引擎适配器）。
3. **保护本地敏感文件**：禁止读取、修改或提交 `google-services*.json`、签名材料、本地 `.env`、`%USERPROFILE%\.codex\`、`%USERPROFILE%\pirten-codex-home\config.toml`。
4. **前端缓存**：修改 `web/` 下任意 JS/CSS 时，须同步递增 `web/index.html` 的 `?v=` 以及 `web/sw.js` 的 `CACHE_NAME` 和 `ASSETS`。
5. **发布与推送**：未经用户确认不推送远端、不发 Release；自有发布源 `chuxijin/multiagent` 使用独立快照历史，快进更新不强推。

## 3. 当前基线（截至 2026-12-29）

- **上游基线**：`v1.4.0`（`versionName=1.4.0`、`versionCode=125`，网关默认版本 `1.4.0`，E2EE 中继上限 `128 << 20`，仅保留简体中文资源）。
- **最近状态**：已将本地 Windows Codex 托管与多连接聚合改动归档为 checkpoint，并完成上游稳定标签 `v1.4.0` 合并（合并前备份分支：`codex/backup-before-upstream-v1.4.0-20261229`）；尚未构建与部署。
- **关键模块**：
  - `internal/codex/`：app-server JSON-RPC 2.0 模型、发现逻辑、持久 WebSocket 客户端、federated 多连接聚合。
  - `internal/codexbridge/`：合并进 `mcg.exe` 的 Windows Codex 桥接入口（`MCODEX_CODEX_BRIDGE=1`）。
  - `internal/proxy/codex_backend.go` / `codex_tools.go`：协议适配、5-Tab 工具与任务面板、分页流、权限映射。
  - `internal/proxy/engine_launch*.go` / `engine_routes.go`：多引擎启动与状态路由。

## 4. 当前未提交改动（`git status`）

围绕 Windows Codex 托管与多连接聚合，以下改动尚未提交：
- **Codex 桥接与 CLI 托管**：`cmd/gateway/main.go`、`internal/codexbridge/`、`internal/codex/cli_server_windows.go`、`cli_server_other.go`、`internal/proxy/engine_launch.go`、`engine_launch_windows.go`、`engine_routes.go`、`scripts/MCG.env.example`、`scripts/Start-MCG.ps1`、`Makefile`、`scripts/Install-MCG.ps1`、`scripts/package-mcg-windows.ps1`。
  - 支持 `MCODEX_CODEX_MODE=auto|desktop|cli`（默认 `auto`）。
  - 支持 `MCODEX_CODEX_HOME` 优先定位对应 managed daemon；`/gateway/engine/versions` 增加 `connectionType`。
- **多连接聚合（federated client）**：`internal/codex/client.go`、`discover.go`、`discover_test.go`、`types.go`、`unix_endpoint.go`、`unix_endpoint_windows.go`、`federated_test.go`、`internal/proxy/codex_backend.go`、`codex_mobile_test.go`。
  - Windows 发现并聚合活动 Desktop `--listen`、普通 CLI `--listen` 及各 `CODEX_HOME` managed daemon；Unix/macOS 仍为单 endpoint。
  - **已验证**：`go test ./internal/codex`、`go test ./internal/proxy -run 'TestEngineLaunch'`、Windows x64 gateway build 均通过；本机 MCG 已部署重启并识别 `codex-cli-daemon`（仅单后端在线，双后端并发聚合待真机验证）。

## 5. 待验证与待办清单

1. **双后端多连接聚合真机验证**：在同时存在两个活跃 app-server 时验证列表合并、路由与实时 delta 不串线。
2. **Codex 手机真机完整闭环**：新会话 → 发消息 → 流式输出 → 审批（含三类 `ServerRequest` 精细映射）→ 允许/拒绝 → 停止/插话 → 多模态附件与图片。
3. **能力补齐**：`turn/plan/updated` 计划卡、`fuzzyFileSearch` 文件提及、会话全文搜索、`command/exec` 交互式终端、ChatGPT 账号 5h/周额度条、任务完成/审批通知推送。
4. **已知遗留测试**：`go test ./cmd/gateway ./internal/proxy` 中仍有既有失败项（含 `TestOpenCodeDeleteConversationCallsNativeDeleteEndpoint` 需复核）；Cockpit 集成测试会进入停止宿主 Antigravity 路径，**隔离前勿直接跑**。
5. **Android 真机回归**：引擎切换隔离、Codex 消息与附件、OpenCode 工具面板、刷新更新提示与通知。
6. **外网中继（后续）**：按 `docs/self_hosted_relay_guide.md` 部署 `cmd/relay`。

## 6. AI 会话开发与安全注意

- 每次会话仅专注一个独立模块并跑对应**离线单元测试**（如 `go test ./internal/codex`），不要全仓扫描或启动真实宿主联调。
- 避免写入任何真实 IP、密钥、Token、邮箱或个人路径；交接单保持简短，接近轮次/上下文上限前及时更新。
- 修改前先查看 `git diff` 确认未提交改动边界；Codex Desktop 为 Store 签名包，更新交由 Store 处理，勿改 WindowsApps。
- 排查协议字段可用 `codex app-server generate-ts --out <dir>`。
