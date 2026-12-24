# MultiAgent

[English](README.md) · 简体中文

MultiAgent 是基于本仓库上游开源代码独立维护的社区分支，包含 Go 网关、Android 与 iOS 客户端，以及内嵌 Web 客户端。本项目不是 Google 产品，也不代表上游仓库维护者。

代码中仍保留部分继承而来的应用标识、服务端点和协议名称，以维持兼容性；这些名称不表示 MultiAgent 运营相应服务。使用网络或推送功能前，请阅读[隐私说明](PRIVACY.md)。

## 项目状态

当前正在准备独立构建与发布：

- 仓库：<https://github.com/chuxijin/multiagent>
- Releases：<https://github.com/chuxijin/multiagent/releases>
- Issues：<https://github.com/chuxijin/multiagent/issues>

目前尚未发布 MultiAgent 安装包。现有构建与仓库内的网关安装脚本仍使用上游发布源。Android 更新源只有在签名密钥兼容且 MultiAgent 版本完成验证后才会切换。

## 构建

### Go 网关

```powershell
go build ./cmd/gateway
```

Windows 打包运行时使用独立的 `mcg` 可执行文件、`~/.multiagent` 数据目录和 `58910` 端口。`mgy` 是上游 Multigravity 的独立网关实例；它与本项目的 MCG 使用不同的可执行文件、数据目录、配对状态和端口。需要同时运行两个实例时，请保持这两套配置隔离；详细关系与部署规则见 [`MCODEX_HANDOFF.md`](MCODEX_HANDOFF.md)。

### Android

```powershell
cd android
./gradlew.bat assembleDirectDebug
```

发布 APK 需要签名配置。不要把 keystore 或密码提交到 Git；配置方式见 `android/app/build.gradle.kts`。

### iOS

在 macOS 上打开 `ios/` 下的 Xcode 项目。分发前还需配置独立 Bundle ID、签名、推送服务和发布设置。

## 来源与许可证

本分支包含基于上游项目修改和派生的代码。MIT 许可证及现有版权声明保留在 [LICENSE](LICENSE) 中；再分发时请一并保留。
