# WS 改动说明

本仓库在官方 Sub2API 之上改进了 OpenAI Responses WebSocket（WS）接入，目的有四个：

- 走 HTTP 桥接的多轮对话不丢上下文。
- 长连接的每一轮都和 HTTP 一样准入和计费。
- WS 占用的内存有上限，管理员可以调。
- 新建的 OpenAI 账号可以统一默认 WS 模式。

## 1. 获取并合入代码

源码仓库是 [youdaowudao/sub2api](https://github.com/youdaowudao/sub2api)，**以 [`main` 主线](https://github.com/youdaowudao/sub2api/tree/main) 为准**。表中的版本号是各项改动首次合入 `main` 的版本。

```bash
git fetch https://github.com/youdaowudao/sub2api.git main
```

整版同步时直接合入 `main`。只接入 WS 改动时，按下表从上到下用 `git cherry-pick <提交>` 逐个合入，同一行按列出的顺序合入。

| 首次进入主线的版本 | 改动与目的 | 源码 |
| --- | --- | --- |
| v0.2.26-1 | **桥接续轮补全上下文。** 客户端续轮只上传新输入。HTTP 桥接把同一连接上一轮的完整输出（文字、推理、工具调用）拼回再转发。找不到上一轮时通知客户端整轮重发，不再丢掉上下文继续转发。 | [PR #38](https://github.com/youdaowudao/sub2api/pull/38) · [续轮上下文](https://github.com/youdaowudao/sub2api/commit/52a5ca798b468dd28a60576a3d6b12ad003b6744) |
| v0.2.26-1 | **逐轮准入。** 长连接的每一轮都重新做与 HTTP 相同的认证、余额、额度和订阅检查，并重新预留余额。修复前首轮通过后，余额耗尽或被撤权仍能继续生成。 | [逐轮准入](https://github.com/youdaowudao/sub2api/commit/d6d470f58f8f8bc4e120a5d4945f7395b941c85d) · [静态检查修复](https://github.com/youdaowudao/sub2api/commit/847d920ce4eea2ae1047f9f0a1c91563131bbafa) |
| v0.2.26-1 | **异常结束照常结算。** 桥接上游异常结束、但已经返回用量的一轮，按正常一轮结算一次，不重复扣费。 | [异常结算](https://github.com/youdaowudao/sub2api/commit/69744cd6adcd22b588f53649da0ad91e721a1a7c) |
| v0.2.26-1 | **桥接流停顿超时与清理。** 桥接读取上游时沿用 HTTP 的数据间隔、首输出时限和保活。客户端断开后限时收尾，释放上游请求和并发槽。 | [停顿超时](https://github.com/youdaowudao/sub2api/commit/f0f38e146f5fa9cf0c93b10f64fb89cd0347e085) · [测试依赖](https://github.com/youdaowudao/sub2api/commit/87a70008f767b4979a6c8aaa267ee0691b3504e4) |
| v0.2.26-1 | **WS 正文内存预算。** WS 消息并入与 HTTP 共用的正文内存预算，WS 最多用一半。握手前检查容量，握手时用 `x-codex-websocket-max-message-bytes` 告诉客户端单条消息上限。容量测量的 CI 步骤加了又撤回，两个提交一并合入。 | [容量测量](https://github.com/youdaowudao/sub2api/commit/eb5b643c621c4364e94de0f29af4c7c01dd590ff) · [内存预算](https://github.com/youdaowudao/sub2api/commit/9ed208685359f4f2e856a86523fea5e8da28ec01) · [测试修复](https://github.com/youdaowudao/sub2api/commit/9f046ce102077bf1766a06ade083bbc38707bd3e) · [静态检查修复](https://github.com/youdaowudao/sub2api/commit/b31c7aaeca3e2c037bb27d50509eae92a6c1f70c) · [撤回测量 CI](https://github.com/youdaowudao/sub2api/commit/6bfc5d7cc0144f8a3b64d9268b2af19d73a9b95a) |
| v0.2.26-1 | **管理员首页「连接方式」卡。** 显示最近 5 分钟用 WS 和用 HTTP 的用户数。 | [连接方式统计](https://github.com/youdaowudao/sub2api/commit/3436e4bcecc924418217a0fc2aa6bd132223dfa6) |
| v0.2.26-8 | **接入预算与运行状态。** 还没发首条消息的连接不再预占整条最大消息的额度。首消息默认时限由 30 秒改为 120 秒。系统设置新增「WebSocket 接入设置」，首页连接方式卡可以按需查看本实例的 WS 运行状态。 | [PR #45](https://github.com/youdaowudao/sub2api/pull/45) · [接入预算](https://github.com/youdaowudao/sub2api/commit/1e366fb9145d155d40fbfe045164492c1f633c64) |
| v0.2.27-2 | **独立新回合提前释放旧历史。** 客户端整轮重发时，先释放旧历史再转发，减少大会话的内存重叠。问题对应官方 [#9202](https://github.com/Wei-Shaw/sub2api/issues/9202)。本仓库沿用统一内存预算，不叠加官方固定的历史容量上限。 | [PR #47](https://github.com/youdaowudao/sub2api/pull/47) · [提前释放](https://github.com/youdaowudao/sub2api/commit/bc3a2df1db9d7e0886e7a37a3a09efc727963e07) |
| v0.2.30-1 | **新建 OpenAI 账号默认 WS 模式。** 系统设置可选关闭、上下文池、透传或 HTTP 桥接。之后通过网站或管理员接口新建的 OpenAI 账号都按这个值写入，请求里已带 WS 字段的除外。 | [默认 WS 模式](https://github.com/youdaowudao/sub2api/commit/95f81290a40abfdb6e11142b0ad688a2b6e4c032) |

以下功能本身不属于 WS 改动，其中的 WS 部分随功能一起交付。只有接入对应功能时才需要合入。

| 首次进入主线的版本 | 功能中的 WS 部分 | 源码 |
| --- | --- | --- |
| v0.2.26-4 | 管理员「运行中请求」也统计 WS 请求。 | [PR #41](https://github.com/youdaowudao/sub2api/pull/41) · [实时请求](https://github.com/youdaowudao/sub2api/commit/34056d64197525bcead0445b5883b928c7a87365) |
| v0.2.26-4 | WS 后续轮同样识别图片意图，用于视频账号的显式接口能力。 | [视频账号能力](https://github.com/youdaowudao/sub2api/commit/e5ac838d302caac17e626efc48f9f56fd8a3650b) |
| v0.2.29-1 | WS 入口同样执行 GPT-6.3 请求校验和持久推理上限。 | [PR #53](https://github.com/youdaowudao/sub2api/pull/53) · [GPT-6.3 校验](https://github.com/youdaowudao/sub2api/commit/ebeb227812a1d6d0915fca7191bb746af714494e) |
| v0.2.29-2 | WS 转发同样按账号映射推理强度。 | [PR #54](https://github.com/youdaowudao/sub2api/pull/54) · [推理强度映射](https://github.com/youdaowudao/sub2api/commit/1105175aad223f486398e02489e06e4cfa06d89f) |

冲突主要出现在 `backend/internal/service/openai_ws_*.go`、`backend/internal/handler/openai_gateway_handler.go` 和 `backend/internal/pkg/httputil/`。「WS 正文内存预算」还涉及 `backend/internal/pkg/apicompat/` 以及 `service` 中的请求转换文件。解决冲突时保留逐轮准入、正文预算计量和续轮历史拼接，以各提交自带的测试通过为准。这些改动不包含数据库迁移。

## 2. 合入后的配置

1. HTTP 桥接只在开启模式路由 v2 后生效：`gateway.openai_ws.mode_router_v2_enabled: true`，环境变量为 `GATEWAY_OPENAI_WS_MODE_ROUTER_V2_ENABLED=true`。
2. 首消息时限默认 120 秒。配置里已写 `gateway.openai_ws.client_first_message_timeout_seconds` 的站点保留原值。
3. **系统设置 → 网关服务 → WebSocket 接入设置** 可以调整接入开关、正文内存预算、首消息时限、单条消息上限和每个 API Key 的连接上限。保存后作用于本实例，消息上限、时限和连接上限只对之后的新连接生效。
4. **系统设置 → 网关服务 → 新建 OpenAI 账号的默认 WS 模式** 没有保存过时为「关闭」，与旧行为一致。要让新账号默认走桥接，选「HTTP 桥接」并保存。已有账号不受影响，需要时用账号列表的批量编辑修改。
