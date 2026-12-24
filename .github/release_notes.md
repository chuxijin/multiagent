# MultiAgent 1.3.9

本版本集成上游正式版 v1.3.9，保留 MultiAgent 品牌、AGY/Codex/OpenCode 引擎适配及 128 MiB 中继请求与响应上限。

## Android 更新

- 版本名 `1.3.9`，版本码 `109`，包名 `com.chuxijin.multiagent`。
- 更新源为 `chuxijin/multiagent` 的正式版 Release，沿用 1.3.8 的 MultiAgent Release 签名。
- 从本仓库安装的同签名旧版本可通过应用内检查更新安装；安装 Android 调试版或其他签名版本的设备不能保证覆盖升级，请勿直接卸载以免丢失数据。

## Windows MCG

- 下载 `Multiagent-Windows-x64.zip`，包含 `mcg.exe` 及独立安装、启动脚本。
- 使用 `.multiagent` 数据目录，保留现有配置与配对信息；本机 MGY 安装不受影响。

## 验证范围与已知限制

- 本机 Windows MCG 1.3.9 已连接 Antigravity 2.43.0，健康与连接状态检查通过。
- 手机未连接 ADB，尚未实测此次更新的覆盖安装、消息发送与流式响应。
- 合并后的 Go 包测试仍有已知失败，涉及 Cockpit 安装提示、CLI 更新与能力列表、本地化文案及云草稿并发用例超时；本版本未宣称全量回归通过。

This release is published by the MultiAgent community fork.

- Project and source: <https://github.com/chuxijin/multiagent>
- Issues: <https://github.com/chuxijin/multiagent/issues>
- Install only artifacts attached to this release and verify their published checksums.
- Android update compatibility depends on the signing key used by the installed app.
- iOS distribution requires separate signing and platform release setup.

See the repository README for current build and release status. Preserve the notices and license terms in `LICENSE` when redistributing.
