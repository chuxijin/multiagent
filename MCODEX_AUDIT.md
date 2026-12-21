# mcodex 日常使用差距与实施顺序

2026-12-15 历史审计快照 · 当时本地 upstream/main 与 HEAD 均为 `b88d7a9`，盘点包括工作区未提交的适配代码。它不代表当前实现状态；当前项目约定见 [MCODEX_HANDOFF.md](MCODEX_HANDOFF.md)。

先保证手机能找到电脑上的会话、看见它正在做什么、对正确的请求作出决定，并且能停止当前轮。原生 Android 从第一批就纳入接口验收。下面的勾选框代表待完成的开发和验证工作。

## 核对范围与证据

- 分别用 PATH 上的 CLI 0.177.4 和运行中的 Windows Desktop 自带的 codex.exe 0.178.0-alpha.5 导出 generate-ts --experimental。当前客户端启用了 experimentalApi。协议能力要按连接的实例判断。仅 Desktop 做了运行时查询。
- **实测** 同网关参数 thread/list(limit=100)，三页各 100、100、26 条，累计去重 24、92、118 个会话。首批仅 8 个不同 cwd，完整结果 22 个。另查 archived=true 有 2 个归档会话。project/list 返回 10 个项目，项目与 cwd 不是一一对应关系。useStateDbOnly=true 配合 updated_at 的第一页有 100 个不同 ID，仍有下一页。计数是本次采样，验收时应比较同一时刻的 ID 集合。
- **实测** 独立连接对一条 active、paginated 会话执行 thread/read(includeTurns=true)，再对该测试连接调用 thread/unsubscribe 得到 notSubscribed。读历史不会自动建立当前连接的线程订阅。thread/search 返回 thread 和 snippet。thread/turns/list、thread/queue/list、thread/backgroundTerminals/list 均返回有效分页结构。
- **实测** model/list 返回 2 个模型，合计覆盖 low、medium、high、xhigh、max。account/rateLimits/read 返回 -32600，本次没有官方窗口样本。
- **临时 Go 测试** 使用仓库外的 go test -overlay 直接调用现有通知处理函数。同调用深度连续两个 delta 通过，第二次经额外一层非内联函数调用时，正文和思考分支均触发 strings.Builder 非零值复制 panic。另一用例发出正文 A 后发送同一 item 的 completed，实时缓冲仍为 A。没有观察到线上进程崩溃或真机重复画面。
- **基线** cmd/gateway 通过，internal/codex 没有内置测试。internal/proxy 全包与独立导出的同版本 upstream/main 均有两项相同失败，分别为 TestSwarmFix_AIAssistSSRFAndStreamRateLimit 和 TestHandleCreateCascade_OrdinarySessionExplicitlyClearsOrchestratorAndPermissions。后者整包运行得到 M467，期望 M532。后续对照基线判断新增回归。
- **待实测** 没有向真实会话发送消息、响应审批、停止或修改会话。未做 Web 点击、Android 构建和真机、托管进程切回 Desktop、官方账号额度或公网验收。下述界面结果和风险据代码判断。

## P0　可用的双端遥控

| 顺序 | 证据与影响 | 改动和验收 |
| --- | --- | --- |
| 1　引擎边界和失败反馈 | [引擎选择](internal/proxy/codex_backend.go#L85) 只读查询参数、Cookie 和环境变量，尚不读 X-Mgy-Engine。未适配 RPC 回 200 空对象，许多网关写操作回 ok。Web [切换](web/js/engine_switcher.js#L47) 在 POST 成功前就换缓存并忽略失败。共享 Cookie 可能使旧标签页与新请求指向不同引擎。草稿 new:home 等键也未分引擎。 | [ ] 每个网关下按引擎隔离列表、模型、草稿、队列和事件流。明确 HTTP 与两条 WS 选路，切换成功后再换状态，丢弃旧连接迟到帧。未支持写操作给出明确失败并禁用入口。验证双标签、切换失败、断网重连和 AGY 回切。 |
| 2　会话和工作区 | [列表](internal/proxy/codex_backend.go#L434) 首批去重后不再取下一页。默认按创建时间取，旧会话最近有更新也可能漏掉。[项目](internal/proxy/codex_backend.go#L821) 从这批 cwd 拼出对象包裹的 projects。[Web](web/js/actions.js#L1831) 和 [Android](android/app/src/main/java/com/antigravity/mobile/data/service/ApiClient.kt#L1246) 需要数组。新建忽略 projectId，URI 仅去前缀。 | [ ] 追游标、跨页去重、防游标重复，按最近活动排序。project/list 映射稳定 ID、名称和根目录，区分未分配的 cwd 与正式项目。测试中文、空格、多根项目、无项目、切换后首发目录和 Git 所在仓库。 |
| 3　连接、订阅和流式 | [网关订阅](internal/proxy/codex_backend.go#L1542) 只订阅 Go 内部事件，thread/resume 目前仅在续发时调用。[客户端](internal/codex/client.go#L232) 在握手完成前即置 connected。重连缺少重新加入和状态校准。[缓冲](internal/codex/client.go#L451) 按 thread 拼接并按值复制 Builder，完成的 item 可能与 [历史快照](internal/proxy/codex_backend.go#L1300) 重叠。 | [ ] 握手成功再就绪，按观看者管理运行线程的 resume 和 unsubscribe，重连先补快照。只读浏览旧会话避免批量唤醒。按 thread、turn、item 合并事件，完成时以最终 item 替换临时内容。验证电脑先发手机只看、工具前后两段话、切后台重进、两端同时打开和托管切回。 |
| 4　停止、插话、排队 | [首发与续发](internal/proxy/codex_backend.go#L1720) 吞掉首轮 start 或 resume 错误。续发只走 turn/start，忽略 deliveryStrategy、clientMessageId。[停止](internal/proxy/codex_backend.go#L1848) 缺必填 turnId，RPC 报错也回成功。单任务停止与整轮中断共用处理。 | [ ] 跟踪当前 turn。空闲走 start，立即插话走 steer(expectedTurnId)，排队优先适配 thread/queue/* 及 changed 通知。保留客户端消息 ID 并验证重试只投递一次。停止指定轮必须确认结果，旧按钮不得停止新轮，单后台任务走独立终止。 |
| 5　审批、问答、权限 | [卡片](internal/proxy/codex_backend.go#L1330) 只有 run_command，缺 options 和 questions。Web [渲染条件](web/js/chat.js#L390) 还要求 [运行态](web/js/chat.js#L2699)，当前 WAITING_FOR_USER 不满足。[审批存储](internal/codex/client.go#L438) 每线程仅一条，提交不校验 requestId，写失败前已移除。[权限](internal/proxy/codex_tools.go#L92) 仅进程内，智能与默认策略相同，续发总是显式覆盖。 | [ ] 以连接、thread 和 RPC requestId 区分请求，收 resolved 精确清除。命令按 availableDecisions，文件按 itemId 关联 patchUpdated 或实际变更，多题按 questionId 返回 answers。单独处理权限申请和 MCP elicitation。恢复桌面有效权限，未显式选择时避免重写。验证同线程两张卡、另一端先答、重连过期、拒绝及自由输入。 |
| 6　原生 Android 从第 1 项同步推进 | [聊天 WS](android/app/src/main/java/com/antigravity/mobile/data/service/StreamWebSocketClient.kt#L556) 取 format=messages。[增量重组](android/app/src/main/java/com/antigravity/mobile/data/service/StreamDeltaReassembler.kt#L45) 要 messages 和 messageIds。[Codex 更新帧](internal/proxy/codex_backend.go#L1595) 只带 steps，首屏可见后续正文可能不动。HTTP messages 忽略 limit、offset、fromOffset。 | [ ] 增加按网关保存的引擎开关，覆盖普通请求、聊天 WS、列表 WS 和通知操作。先用完整消息帧保证刷新，再复用原版消息增量和分页约定。补 Max、隐藏 AGY 专属项、修正重新嗅探和版本展示。用 APK 验证两端轮流发、翻页、重连、审批、停止、文档图片视频预览。 |

**首轮验收场景**　AGY 留一份未发草稿，切 Codex 找到老项目中的活动会话。电脑发起，手机仅打开即可看到持续输出。手机插话后排队一条消息，任一端答复审批，另一端卡片消失。短暂断网恢复后停止指定轮，电脑同步结束。回 AGY 检查草稿、列表、模型、权限和任务。用独立测试会话覆盖命令允许和拒绝、文件审批和多题问答。

## P1　日常输入、历史和任务进度

- [ ] **附件、草稿与提及**　[发送](internal/proxy/codex_backend.go#L1744) 只处理文本和斜杠名称，纯图报空、图文会丢图。Web [精简草稿请求](web/js/actions.js#L78) 只带版本和范围，网关未还原，400 也不会触发 409 回退。统一首发、续发、插话和排队的输入转换，复用已有附件存储。图片用 localImage 或 image，普通文件用可访问的文件引用，明确提示不支持的格式。接 fuzzyFileSearch 和 contextItems，按路径区分同名技能。验收纯图、图文、文件、过期附件、跨端草稿和重复提交。
- [ ] **会话管理与搜索**　Web [归档](web/js/nav.js#L5058)、改名、置顶和移动项目实际调用 UpdateConversationAnnotations，当前落入空成功；已归档列表也未接。优先接 thread/name/set、archive、unarchive、readState/update 和 thread/search，按需用 searchOccurrences 定位命中。验证重开后两端一致。置顶等无等价行为时明确作用范围。删除和归档错误必须上报。
- [ ] **长历史和消息定位**　[120 步窗口](internal/proxy/codex_backend.go#L1497) 仅切 steps，初始帧仍附完整 messages，上游仍取全历史。分页线程优先用 thread/turns/list 和 thread/items/list。统一工具聚合消息与步骤的索引，保留 item、turn 映射，区分预估和实际步数。验证长会话首包大小、向上翻页期间来新消息、搜索定位与重连。
- [ ] **计划、子代理、工具和变更**　接 turn/plan/updated、item/plan/delta 和历史 plan，补 collabAgentToolCall、subAgentActivity、dynamicToolCall、图片生成及压缩提示。区分任务清单和计划模式。按轮接 turn/diff/updated，避免把历次修改累计当作当前差异。验证多代理、工具输出更新、重复编辑同一文件和刷新回放。
- [ ] **分叉与回退**　[Web](web/js/phase3.js#L3441) 传 stepIndex、createWorktree，[网关](internal/proxy/codex_backend.go#L1887) 只传 threadId。按 turn 边界使用 lastTurnId 或 beforeTurnId。工作树另行处理。thread/revert 只回退分页会话历史，不回滚本地文件，客户端应分别呈现可用范围。
- [ ] **锁屏通知**　将完成、失败、待审批和待答复事件接入 notifier，按引擎和请求去重。验证锁屏跳转、另一端已处理卡片、推送到达前切换网关。先在局域网验证，再测中继。

## P2　专项能力和上线

- [ ] **工具与终端**　[后台任务](internal/proxy/codex_tools.go#L647) 只枚举活跃会话。区分现有后台终端的 list、terminate 和新交互终端的 command/exec、outputDelta、write、resize、terminate。验证日志、输入、断开和退出。定时 TOML 当前统一标为 running，需读真实状态。MCP 刷新失败、插件和定时管理未支持的动作应显示准确结果。
- [ ] **额度展示**　[根路由](cmd/gateway/main.go#L6455) 对 Codex GET 直接回空，POST refresh 和 tokens/history 仍走原逻辑。P0 先隔离这些请求。官方用户再接 account/rateLimits/read、updated，按实际窗口长度、剩余比例和重置时间展示。当前用户无可用数据时隐藏。上下文水位与账号额度分开。
- [ ] **外网**　局域网双端验收后再做自建 relay、Caddy、扫码、E2EE、断线恢复与通知回跳。确认中继完整保留引擎选择和两类 WS。范围限电脑 Web 和 Android，不改 iOS。

## 保持可合并

将连接、会话状态、输入和审批留在 internal/codex，按职责拆分 internal/proxy/codex_*.go。复用原版 DTO 和流式组帧逻辑。每次改 Web JS 或 CSS 同步更新 index.html 的资源版本和 sw.js 的 CACHE_NAME、ASSETS。每批用 AGY 对照场景与 Codex 协议样例回归。本段建议及当时的变更规模只代表 2026-12-15 审计快照，后续按当前代码复核。

