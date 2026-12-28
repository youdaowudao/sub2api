# 管理员 API 密钥

受限管理员密钥用于自动化管理指定资源。它与调用模型使用的用户 API Key 不同，也不等同于管理员登录会话。通过请求头 `x-api-key` 使用。默认采用受限模式：只有权限目录明确登记的接口和操作才会开放，新增接口不会自动继承权限。确需旧版完整管理能力时，可显式开启下述全权兼容模式。

## 创建与配置

管理员登录后，在「系统设置 → 安全」的管理员访问密钥区域创建密钥。权限目录和分组加载成功后才能创建。

1. 填写名称、备注、到期时间及允许的 IP/CIDR。到期时间使用本地时间，留空表示永不过期；IP 列表留空表示不限制来源 IP。
2. 添加资源规则，分别选择操作、分组、账户类型和平台。新建规则不勾选任何操作或账户类型，全站权限也全部关闭。
3. 按需独立勾选全站权限，保存后立即复制完整密钥。完整密钥仅在创建或轮换的当前响应中出现，关闭展示后不能从列表重新读取。

创建、更新、停用/启用、轮换、撤销和删除记录均沿用系统二次验证流程；是否弹出验证由系统的 step-up 配置和当前授权状态决定。密钥生命周期接口只接受管理员 JWT 会话，受限密钥不能管理自身或创建其他管理员密钥。

已有旧版全权密钥时，页面显示兼容折叠区，可轮换或删除。页面不再提供新建旧版单一密钥的入口；新密钥可选择受限模式、账号管理全权访问或需确认的全权兼容模式。

## 全权兼容模式

每枚密钥可单独开启「全权访问（兼容旧版管理员 Key）」，默认关闭。开启前弹窗说明影响，必须输入确认文字；取消不会改变授权。关闭后恢复原资源规则，启用全权期间这些规则只保留配置、不参与限制。

- 全权模式使用原管理处理器及完整响应，可访问全部管理资源和未来新增的管理接口，包括敏感数据、账户及财务配置。它不是普通权限目录的「全选」。
- `policy.full_access` 控制模式。创建全权密钥或从受限切换到全权时，请求必须显式携带 `confirm_full_access: true`；服务端检查确认，确认值不保存为授权。
- 密钥管理接口始终只接受管理员 JWT 会话。系统启用 step-up 时，要求二次验证的接口继续拒绝机器密钥；全权模式不会绕过这些要求，也不替代模型调用使用的用户 API Key。
- 有效期、来源 IP、启停、轮换、永久撤销、按 Key 限流及审计继续生效。审计包含全权状态，模式修改记录变更前后状态。
- 并发编辑可能返回 `ADMIN_KEY_CONFLICT`，应重新读取当前配置后编辑，不要盲目覆盖。相同幂等键跨密钥或授权策略重用会冲突，不能重放其他权限下的结果或重复执行财务操作。

## 账号管理全权访问

「账号管理全权访问」是独立于全站全权的选项，默认关闭。管理员在密钥设置中主动开启并输入「账号管理全权」确认后保存，已有密钥无需轮换。策略字段为 `policy.account_full_access`；创建或从关闭切换为开启时，需要 `confirm_account_full_access: true`。确认值只用于当次请求，不会保存。关闭后恢复原有细粒度账号规则；全站全权模式优先，原账号开关和规则仍保留。

- 此模式允许管理全部上游账号（包括未分组账号），使用现有普通账号 API 与业务校验，支持正常账号管理领域内的未来功能。不要求额外勾选账号细项。
- 不同时授予独立分组、代理、用户、财务、站点设置及密钥管理权限。可绑定已有分组或代理；原始凭据导出、账号与代理数据包、站点级设置及原会话/二次验证要求不因该模式放开。
- 账号详情和列表返回普通管理响应，凭据按原普通接口脱敏。完整配置编辑须保留未修改的普通配置；未提交的敏感凭据遵循原普通接口的保留规则。
- 启用前更新自动化客户端。以下四个重叠写接口必须携带 `X-Admin-Account-Contract: standard`，并使用普通管理请求参数：
  - `POST /api/v1/admin/accounts`
  - `PUT /api/v1/admin/accounts/:id`
  - `POST /api/v1/admin/accounts/bulk-update`
  - `POST /api/v1/admin/accounts/import/codex-session`

缺失合同头或使用旧受限专有字段（如 `model_mapping_patch`、`compact_model_mapping_patch`、`video_settings_patch`、`proxy_mode`）会返回 400，本次未保存。不要把旧受限详情结果作为完整 credentials 直接写回。普通列表的未分组筛选使用 `group=ungrouped`，而不是旧受限模式的 `group=-1`。

例如修改账号的普通显示名称（不提交 credentials）：

```http
PUT /api/v1/admin/accounts/123
Content-Type: application/json
X-Admin-Account-Contract: standard

{"name":"示例账号"}
```

账号 CRS 同步须明确提交 `sync_proxies: false`，否则返回 403 且不执行同步。普通账号用量和额度读取可能触发已有上游探测、快照更新、自动维护和状态恢复；可能消耗上游额度或重置次数，不再保证旧受限查询的副作用边界。旧受限模式的接口合同、授权和副作用不变。

## 自动化查询与操作权限

以下账户权限均放在资源规则中，按同一规则的分组、账户类型和平台校验；分组权限只按分组和平台校验。升级不会给已有密钥自动增加这些权限。

| 权限 | 用途 |
| --- | --- |
| `accounts.identity.read` | 账户邮箱、套餐、订阅到期及创建时间；列表/详情仍需 `accounts.read` |
| `accounts.usage.read` | 单个及批量账户额度查询、主动刷新，以及列表/详情中的周额度快照 |
| `accounts.stats.read` | 单个/批量今日统计与历史统计，包含请求数、Token 和费用 |
| `accounts.options.write` | 创建 OpenAI OAuth 账户时写入已列明的身份和连接选项 |
| `accounts.rate.write` | 创建/修改账户计费倍率 |
| `groups.list.read` | 所选分组的 ID、名称、平台与状态，不含费率或模型配置 |
| `groups.capacity.read` | 所选启用分组的容量；统计整个分组，不按账户类型裁剪 |
| `openai.quota.read` | OpenAI 额度、点数及重置次数查询和展示快照刷新 |
| `openai.quota.reset` | 执行 OpenAI 上游额度重置，可能消耗可用次数 |
| `claude.resets.read` | 查询 Claude OAuth 账户的剩余重置次数、到期时间和可清除窗口；只读，不消耗次数。兑换不对受限密钥开放 |
| `openai.referrals.read` | 查询邀请资格与名额并刷新展示快照 |
| `openai.referrals.invite` | 实际发送邀请；不由邀请查询权限附带授予 |

`openai.tokens.refresh` 是独立的**全站权限**：仅刷新调用方提交的 OpenAI 令牌并返回新令牌，不读取服务器已有账户凭证。指定代理必须存在、启用且未过期；无效代理不会静默回退为直连。它与 `accounts.refresh`（刷新已保存的授权账户凭证）不同。

账户列表接受 `group` 筛选，省略或 `group=` 表示不指定分组，`-1` 表示未分组；筛选不会扩大授权范围。分页返回 `items/total/page/page_size/pages`。周额度是当前快照（`codex_usage_updated_at`、`codex_7d_used_percent`、`codex_7d_reset_at`），不是历史事件记录；缺失不伪装为零用量。

批量查询一次接受 1 至 100 个账户 ID，先验证所有账户范围，再读取统计、缓存或访问上游。混入未授权账户时整批拒绝。受限 OpenAI 额度刷新只调用额度查询接口，不发送模型探测请求。只读额度权限不授权消耗重置次数、发送邀请或恢复账户状态及调度。影子账户借用母账户凭证时，母账户也必须有对应操作权限。重置或发送邀请后的响应仍分别检查额度或邀请读取权限，身份信息另行验权；响应不会返回完整凭证、任意 `extra` 或原始上游错误。

`accounts.options.write` 仅开放创建 OpenAI OAuth 账户时的 `extra.email`、`openai_oauth_responses_websockets_v2_mode`、`openai_oauth_responses_websockets_v2_enabled` 和 `openai_long_context_billing_enabled`，不能任意写入 `extra`、额度快照、影子关系或声明隐私设置成功。为兼容已有客户端，字符串 `privacy_mode` 入参会被移除，隐私状态仍由服务端原流程确认。创建倍率独立需要 `accounts.rate.write`，写入凭证及身份元数据仍遵循对应凭证权限。

## 账户规则如何匹配

对于同一项账户操作，一条规则内部必须同时满足以下条件（AND）：

- 该操作出现在 `permissions` 中。
- 账户类型出现在 `account_types` 中。空列表表示没有账户操作权限，而非所有类型。
- `platforms` 为空，或者账户平台命中其中一项。
- 已分组账户至少命中一个所选分组，或规则启用了 `all_groups`；未分组账户必须显式启用 `include_ungrouped`。

多条规则之间是 OR：任一完整规则允许该项操作即可。不能将一条规则中的账户类型、另一条规则中的分组或平台拼起来授权。不同操作会分别检查其所需权限；写入凭证、修改网络、状态、调度、模型和分组关联不是「编辑名称与备注」的附带能力。

`all_groups` 包含未来新增的分组，但不自动包含未分组账户。新建账户的每个目标分组、以及调整关联时新增或移除的目标分组，还必须通过对应操作的分组检查。

**共享账户仍是一个账户资源。** 账户关联多个分组时，命中其中一个授权分组可能允许对该账户执行已授权操作。改凭证、改状态、刷新或删除会影响所有使用该账户的分组。界面会明确提示这一点；请按共享影响授予操作。受限账户响应只返回允许读取的分组关联，不代表该账户没有其他关联。

## 分组模型是实际准入限制

`groups.models.read` 和 `groups.models.write` 是资源规则中的独立权限。它们按同一规则的分组与平台检查，账户类型不限制整个分组的配置，也不要求同时授予账户操作或全站权限。

此处修改的是上游 `model_allowlist`，会影响整个分组可调用的模型，不能当作只改变前端展示的列表。写接口只允许单独提交 `model_allowlist`，不能借此修改费率等其他分组设置。只授予分组模型读取时，响应仅提供分组 ID、名称、平台和模型白名单；授予全站 `groups.read` 后才可读取完整分组配置。

读取指定分组的候选模型须有该分组的读取授权，或者全站 `groups.read`。读取默认模型候选（分组 ID 为 `0`）须独立授予 `models.defaults.read`。

## 全站权限和响应边界

`global_permissions` 与资源规则独立，不受所选分组或账户类型约束。例如 `users.read`、`dashboard.read`、`payment.read` 可读取全站相应数据。选择某个分组不会将这些权限限制为该分组；反过来，选择分组也不会隐式获得这些权限。

权限目录按接口与 HTTP 方法精确登记。当前不提供 `payment.mark_paid` 或退款预览权限；不要把退款、取消订单、重新履约等其他权限当作这些动作的替代。

受限响应按用途收窄：

- 账户读取返回基本管理信息和模型映射，不返回 OAuth token、API 密钥、任意 `extra` 或完整凭证。`accounts.credentials` 是写入权限，不提供读取凭证的能力。
- 代理候选包含 ID、名称、协议、主机、端口、状态与到期时间，不包含代理认证用户名或密码。
- 用户资料采用字段白名单；联系方式需要 `users.read`，余额字段需要 `users.balance.read`，分组配置字段需要 `groups.read`。用户响应不嵌入订阅和用量关联数据，这些能力由各自接口及权限控制。
- 订阅响应不嵌入用户、分配管理员或完整分组；仅有订阅或平台额度写权限时，成功响应只确认资源 ID，不附带独立读取权限的数据。
- 用量记录仅返回请求自身的用量、计费快照及关联 ID，不嵌入用户 API Key、账户凭证或用户财务资料。优惠码使用记录及公告阅读记录也只返回记录字段与用户 ID。
- 请求错误详情等敏感运维数据有单独权限。全站读取权限仍可能包含业务敏感数据，应只授予任务确实需要的项。

## 密钥存储、轮换与撤销

完整密钥由随机字节生成，数据库保存 SHA-256 摘要及用于展示和定位的前缀，不保存可供重显的完整密钥。客户端应把密钥放入密钥管理器或运行环境的秘密变量中。

停用可再次启用；到期或不符合允许 IP 的密钥不能认证。轮换立即使旧密钥失效并返回一次性新密钥。永久撤销不可恢复。只有已撤销密钥才可以删除列表记录；删除只移除管理列表展示，历史操作记录继续保留。

编辑时若没有修改到期时间，前端会保留服务端原始值，避免将秒数、微秒或时区信息截断。

## 代理查询与自动选择

`proxies.read` 是全站权限，与账户的 `accounts.network` 分开。前者用于获取安全候选信息，后者控制为授权账户设置接入地址、代理与连接选项。

- `GET /api/v1/admin/proxies` 使用 `page`、`page_size` 和 `search`，默认每页 50，最多 100。
- `GET /api/v1/admin/proxies/all` 为兼容客户端返回数组；显式传入分页参数时按分页查询，分页信息在 `X-Total-Count`、`X-Page`、`X-Page-Size` 和 `X-Total-Pages` 响应头中。
- `/proxies/all` 未传分页参数时，从全池重新随机抽样最多 50 个候选，不排除已被账户使用的代理；响应设置 `Cache-Control: no-store`。
- `ids` 可回显已选代理，一次最多 100 个不同 ID，按请求顺序返回实际存在的记录。

受限账户写入与 Codex 导入支持 `proxy_mode`：`direct`（直连）、`specified`（正数 `proxy_id`）、`random`（随机）、`least_used`（最少使用）。自动选择由服务端在账户写事务内从启用且未过期的代理中完成，无可用代理则失败。自动模式不能同时指定正数 `proxy_id`；旧字段 `random_proxy: true` 兼容随机模式，不能与其他模式冲突。随机候选查询与写入时自动选择是两个独立行为。

## Codex 会话导入

受限密钥可使用 `POST /api/v1/admin/accounts/import/codex-session`，但不会回退到全权管理员导入流程。

- 必须明确提供 `group_ids`；新账户固定为 `openai` 平台、`oauth` 类型，目标分组逐一检查。
- 新建需要 `accounts.create`、`accounts.credentials` 和 `accounts.schedule`。更新匹配账户会重新检查当前资源和对应写权限；调整关联还需要 `accounts.groups`。
- `base_url`、代理、指纹或 WebSocket 连接配置需要 `accounts.network`；`model_mapping` 需要 `accounts.models.write`。
- `credential_extras` 只接受独立授权的 `base_url`、`model_mapping`；`extra` 只开放已登记的 Codex 指纹及 WebSocket 选项，不支持任意字段透传或跳过混合渠道风险检查。
- 导入只按当前条目的身份查询受限候选，响应不返回候选凭证。更新已有账户时仍会在写入阶段重验身份与权限。

## API 示例

以下域名、密钥、JWT、ID 和会话内容均为占位符。通用成功响应使用系统现有响应封装。

管理员会话创建受限密钥（如系统要求 step-up，应先完成当前二次验证流程）：

```bash
curl 'https://example.invalid/api/v1/admin/settings/admin-api-keys' \
  -H 'Authorization: Bearer <ADMIN_JWT>' \
  -H 'Content-Type: application/json' \
  --data '{
    "name": "只读 OAuth 工具",
    "description": "读取指定分组的 OpenAI OAuth 账户",
    "enabled": true,
    "expires_at": null,
    "allowed_ips": ["192.0.2.10/32"],
    "policy": {
      "rules": [{
        "permissions": ["accounts.read"],
        "group_ids": [123],
        "all_groups": false,
        "include_ungrouped": false,
        "account_types": ["oauth"],
        "platforms": ["openai"]
      }],
      "global_permissions": []
    }
  }'
```

使用受限密钥读取账户：

```bash
curl 'https://example.invalid/api/v1/admin/accounts?page=1&page_size=20' \
  -H 'x-api-key: <SCOPED_ADMIN_KEY>'
```

已授予所选分组的 `groups.models.write` 后，单独更新其模型白名单：

```bash
curl -X PUT 'https://example.invalid/api/v1/admin/groups/123' \
  -H 'x-api-key: <SCOPED_ADMIN_KEY>' \
  -H 'Content-Type: application/json' \
  --data '{"model_allowlist":{"enabled":true,"models":["<MODEL_ID>"]}}'
```

具备上述导入所需权限后，新建 Codex OAuth 账户并由服务端随机选择代理：

```bash
curl 'https://example.invalid/api/v1/admin/accounts/import/codex-session' \
  -H 'x-api-key: <SCOPED_ADMIN_KEY>' \
  -H 'Content-Type: application/json' \
  --data '{
    "content": "<CODEX_SESSION_CONTENT>",
    "name": "导入账户",
    "group_ids": [123],
    "update_existing": false,
    "proxy_mode": "random"
  }'
```

生命周期接口位于 `/api/v1/admin/settings/admin-api-keys`：`GET` 列表及目录、`POST` 创建、`PUT /<KEY_ID>` 更新、`POST /<KEY_ID>/rotate` 轮换、`DELETE /<KEY_ID>` 永久撤销、`DELETE /<KEY_ID>/record` 删除已撤销记录。更新请求包含完整配置与策略；不要将未提交字段当作保持原值的 PATCH 语义。


## 受限定价与模型配置

在原密钥页面按需单独勾选下列权限，继续使用资源规则中的分组、平台和账户类型限制。不应给仅用于配置价格和模型的自动化工具勾选全权、凭证管理、用量、订单或财务权限。

| 权限 | API（前缀 /api/v1/admin） |
| --- | --- |
| groups.pricing.read | GET /groups/:id |
| groups.pricing.write | PATCH /groups/:id |
| groups.status.write | PATCH /groups/:id 的 status |
| accounts.config.read | GET /accounts、GET /accounts/:id |
| accounts.model_config.write | PUT /accounts/:id 的两类映射补丁 |
| accounts.videos.write | PUT /accounts/:id 的视频设置补丁；同时拥有 accounts.create 时可初始化 |
| accounts.video_cost.preview | POST /accounts/video-pricing-preview（指定账号、模型的公开价预览） |
| video_tasks.read | GET /video-tasks?task_id=... |
| video_tasks.charge_check | POST /video-tasks/:task_id/check-upstream-charge |
| models.pricing.defaults.read | GET /channels/model-pricing?model=example |

先用原分组列表权限定位分组 ID，再读取详情备份当前价卡（平台、完整模型集合、所有业务字段）。需要知道对外模型如何映射到账号时，可显式添加 `?include_channel_mapping=true`，只返回该授权组关联的有效渠道映射和模型限制开关；不主动探测上游。参考价用于人工或自动化工具对照，不会自动写入组价。

按模型修改当前价卡：

```json
{
  "model_pricing_patch": {
    "upsert": [{"platform":"openai","models":["example-a"],"billing_mode":"per_request","per_request_price":0.2}],
    "remove": [{"platform":"openai","models":["retired-example"]}]
  }
}
```

每个 upsert 包含目标模型集合的完整价卡；只修改共享价卡中的一个模型时，其他模型保持原价。定位使用平台标签和归一化字面模型名（通配模式不会展开）。备份恢复时提交原完整 models，并去掉价卡及 intervals 的 id、channel_id、pricing_id、created_at、updated_at；对新加的模型用 remove 删除。读取后核对。

当前卡片业务字段：models、platform、billing_mode、input_price、output_price、cache_write_price、cache_write_1h_price、cache_write_12h_price、cache_read_price、image_input_price、image_output_price、per_request_price、fast_multiplier、flex_multiplier、ultrafast_multiplier、reasoning_effort_multipliers、intervals。intervals 使用原 min_tokens、max_tokens、tier_label、input/output/cache 各档价及倍率、per_request_price、sort_order。Token 价格 API 使用美元/Token（网页显示美元/百万 Token）；旧 video 模式的 per_request_price 及分辨率分档价在分组视频计费中为美元/秒。

独立的 `video_model_prices_patch` 接受
`{"upsert":{"example-video":{"720p":0.1}},"remove":["retired-video"]}`。
upsert 替换该模型族的完整分辨率价格字典；改一个分辨率时须保留该族其他分辨率。

同一个分组 PATCH 还可独立修改原收费参数：

- rate_multiplier、long_context_pricing_enabled、image_count_billing、image_rate_independent、image_rate_multiplier、batch_image_discount_multiplier、batch_image_hold_multiplier。
- video_rate_independent、video_rate_multiplier、peak_rate_enabled、peak_start、peak_end、peak_rate_multiplier。
- image_price_1k、image_price_2k、image_price_4k、video_price_480p、video_price_720p、video_price_1080p、web_search_price_per_call、search_price_per_1k、audio_realtime_price_per_min、audio_tts_price_per_million_chars、audio_stt_price_per_hour、free_openai_fast。

沿用原校验与计费单位。可空旧价用负数清除覆盖；不接受修改分组平台、利润控制、路由等其他字段。单独授权的 status 接受 active/inactive。

账号详情是本站安全配置读取，不返回上游密钥、令牌或接入地址。普通及 Compact 映射支持分别增量修改：

```json
{
  "model_mapping_patch":{"upsert":{"example-public":"example-upstream"},"remove":["retired-model"]},
  "compact_model_mapping_patch":{"upsert":{"example-public":"example-compact"}}
}
```

恢复时重新 upsert 改前的对应键值并 remove 新增键；不会覆盖其他映射。客户对外模型名可能先经渠道映射，再经账户映射得到上游基础名。新本地读取权限不授予 /accounts/:id/models 主动发现接口。

当前 OpenAI API Key 账号的视频设置：

```json
{"video_settings_patch":{"enabled":true,"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":8,"default_seconds":5}}}
```

第一次建立视频配置必须明确 enabled:true 和完整默认规格。标准模式支持自定义分辨率、离散时长、按秒换名、参考素材及成本；简单模式保留旧四项编辑和隐藏的高级配置。两种映射补丁均接受可选 `order`（修改后全部源键顺序，无重复），省略时保留旧有效顺序并排序追加新键。详情 GET 返回实际保存的两个映射及顺序、视频显式配置、调度参数和限制时间。`expires_at` 读取时间字符串/null，写入 Unix 秒。

按模型增量写入示例（虚构价格）：

```json
{"video_settings_patch":{"overrides":{"upsert":{"base-model":{"cost_rules":[{"resolution":"720p","min_seconds":5,"max_seconds":10,"unit":"per_second","price":0.03,"has_reference_video":false}]}},"remove":["retired-base"]}}}
```

`upsert` 完整替换目标模型的显式覆盖行，先读取并保留该行其他字段；未指定模型不变。`remove` 恢复默认继承，`defaults` 完整替换默认行而保留覆盖表。默认/覆盖字段：resolutions/min_seconds/max_seconds/default_seconds、allowed_seconds、models_by_seconds、reference_limits（max_images/max_videos/max_audios/max_total、allow_first_frame/allow_last_frame/allow_image_base64、image_base64_max_bytes/base64_total_max_bytes、allow_audio_only/require_image_or_video、reference_resolutions）、reference_upstream_limits（video_min_seconds/video_max_seconds/video_total_max_seconds/video_total_le_output/audio_total_max_seconds）、cost_rules、expected_minutes、longest_observed_minutes、timing_note。根层另支持 reference_format（arrays/frame_and_references）和 status_identity（strict/path_bound）。缺省继承，cost_rules:[] 清除继承，明确 price:0 代表零成本。更新后 GET 核对。不返回真实上游密钥、接入地址、代理凭证或完整 credentials/extra。

新版分组视频价格通过原 `model_pricing_patch.upsert` 提交目标价卡，如 `{"platform":"openai","models":["public-model"],"billing_mode":"video","video_rules":[{"resolution":"720p","min_seconds":5,"max_seconds":10,"unit":"per_item","price":0.2,"has_reference_video":false}]}`。按秒 per_second、按条 per_item；空分辨率为任意，秒数范围含边界，有无参考视频独立匹配，售价必须正数。原共享价卡、其他模型和旧规则保留。组详情可按原 `include_channel_mapping=true` 读 mapping/order/restrict_models。售价按对外模型，成本和规格按基础上游模型。

### 视频 AI 辅助接入预设

在设置页每条授权规则中点击「应用视频 AI 辅助接入权限」，补选16项：accounts.config.read、accounts.model_config.write、accounts.videos.write、groups.pricing.read、groups.pricing.write、accounts.video_cost.preview、video_tasks.read、video_tasks.charge_check、accounts.create、accounts.credentials、accounts.network、accounts.status、accounts.schedule、groups.list.read、groups.models.read、groups.models.write。仍可手动调整，不改变分组、平台、账号类型、全权、密钥启停或期限。选择明确的 OpenAI/apikey 资源范围。

1. 使用既有 `POST /accounts`，按原 create/credentials/network 和补丁权限分别授权，显式 group_ids，按上游容量指定 concurrency/priority（需 schedule；省略原 API 为0，不限制并发），schedulable:false（需 status），可在同次提交模型和视频补丁。读回后按原 `/accounts/:id/schedulable` 启用。开关为真不保证实际可用，检查状态、有效期、限流时间。
2. 受限 POST `/accounts/video-pricing-preview` 仅接受 `{"account_id":123,"models":["base-model"],"conversion_factor":"1","upstream_group":"default"}`。具体模型是账号已存在的映射目标或明确覆盖名；服务读取授权账号保存地址及代理，按原公开接口获取报价，不携带上游凭证，不保存。预览结果的有效 cost_rules 通过独立写权限提交目标覆盖行，GET 核对。未知参考价格不填零；不能确认则保留现有规则。
3. 先选择已授权、标准模式、余额计费且允许图片生成的测试分组和已有客户测试密钥，核对白名单及现有渠道准入。不满足且无修改权限时如实报告，不自动放宽。用客户密钥原 POST `/v1/videos`；已有本站号的不确定受理先查询，不重复提交。
4. 管理 GET `/video-tasks?task_id=video_...` 仅完整单个本站号，原任务组、当前关联账号及平台/类型同一规则授权。返回真实账号/组/模型、发送标记、生成/结算/退款、存储、安全失败说明、可信上游任务号和查账标识状态；发送标记不保证送达。只验证实际命中目标线路的成功及已发送失败退款订单，不返回用户隐私。
5. 管理 POST `/video-tasks/:task_id/check-upstream-charge` 标准模式单笔核查授权已发送终态任务，服务器使用原线路及可靠原标识，保存核查证据，不改变资金。confirmed 为可信消费记录，明确 quota=0 才是零；ratio_unavailable 为已确认原额度但不能换算，no_record/unverified 不等于零，冲突按原证据规则处理。之后 GET 核对，GET 不主动调用上游。不返回原上游请求号、密钥、日志原文。

## 暂停及限时启用

管理员登录后通过原密钥卡片暂停、恢复、启用 2 小时或 4 小时，不会更改密钥本身的有效期、IP 白名单和权限。到点后新认证自动拒绝，无需定时任务；已经认证的在途请求不被强行中断。

PATCH /settings/admin-api-keys/:id/status 仍要求管理员 JWT 会话和原二次验证。请求体为 `{"enabled":false}`、`{"enabled":true}` 或 `{"enabled":true,"hours":2}`（也可指定 4 小时）；同时建议传入当前 item 的原样 updated_at 字符串作为 expected_updated_at。发生并发冲突先刷新。已经到绝对有效期的密钥须先修改有效期，已永久撤销的密钥不可恢复。普通权限编辑保留本次启用截止；恢复不限时使用卡片按钮。
