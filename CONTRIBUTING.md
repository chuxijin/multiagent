# Contributing to MultiAgent

MultiAgent is an independent community fork. Bug reports, fixes, localization improvements, documentation updates, and focused pull requests are welcome.

## Before contributing

- Open an issue before large architectural changes or new cross-platform behavior.
- Keep changes focused and describe affected platforms and compatibility impact.
- Do not commit signing keys, credentials, pairing tokens, private URLs, or production data.
- Preserve the upstream MIT license and copyright notices in derived files.
- Do not weaken authentication, encryption, workspace path checks, or platform permission boundaries.
- Add or update targeted tests for behavior changes. Avoid unrelated formatting or generated-file churn.

## Repository map

| Path | Description |
| --- | --- |
| `cmd/`, `internal/` | Go gateway and shared services |
| `android/` | Android application and build variants |
| `ios/` | iOS application and extensions |
| `web/` | Embedded web client |
| `scripts/` | Build and operational scripts |
| `docs/` | Project documentation |

## Local verification

Run the smallest relevant checks for the files you change. Examples include focused Go package tests, Android unit tests for the affected module, and the applicable web or iOS checks. Include the exact command and result in your pull request. Do not claim a check passed if it was not run.

## Pull requests and security reports

Use a clear summary, explain the user-visible effect, list testing performed, and mention any follow-up work. Report security issues using the private reporting guidance in [SECURITY.md](SECURITY.md); avoid putting exploit details or secrets in public issues.

## 简体中文

MultiAgent 是独立维护的社区分支。欢迎提交缺陷修复、本地化改进、文档更新和范围清晰的 Pull Request。

- 大型架构调整或跨端行为变更前，请先开 Issue 讨论。
- 说明涉及的平台及兼容性影响，保持改动范围聚焦。
- 不要提交签名密钥、凭据、配对令牌、私有地址或生产数据。
- 派生文件须保留上游 MIT 许可证和版权声明。
- 不得削弱认证、加密、工作区路径校验或平台权限边界。
- 行为变更应补充或更新针对性测试；避免无关格式化和生成文件变更。

提交 PR 时请说明用户可见效果、涉及平台、实际运行的验证命令及结果。安全问题请按 [SECURITY.md](SECURITY.md) 的私密报告指引提交，不要在公开 Issue 中发布漏洞利用细节或机密信息。
