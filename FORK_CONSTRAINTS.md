# FORK_CONSTRAINTS.md — Sdongmaker/new-api 项目约束

> 本文档定义 `Sdongmaker/new-api` 自有分支仓库的核心开发边界、上游同步原则与冲突裁决规范。所有贡献者与 AI Agent 在本仓库开展需求设计、编码、Code Review、发布构建及上游同步前，均须完整阅读并严格遵守本文档。

---

## 一、项目定位与发布方式

1. **仓库定位**：`Sdongmaker/new-api`（`origin`）是基于官方上游 `QuantumNous/new-api`（`upstream`）维护的自有分支仓库。本仓库的**唯一自研业务域为「代理功能体系」**（及配套自有镜像/发版运维链路），其余一切功能、通用底座与核心技术性中转能力均以官方上游为基准持续同步。
2. **镜像与更新链路**：后续容器镜像构建、分发与仓库更新均指向我方自身（`Sdongmaker/new-api` 及我方自有镜像仓库），以保障代理功能与分支版本的自主交付节奏。
3. **与仓库既有规范的关系**：
   - 本文档与根目录 [AGENTS.md](./AGENTS.md)、前端 [web/AGENTS.md](./web/AGENTS.md) 及计费规范 [.agents/rules/billing.md](./.agents/rules/billing.md) 共同生效。
   - 本文档负责明确 **「唯一自研业务域（仅代理功能） / 非代理域与核心中转上游基准 / 上游同步与冲突裁决」**；具体编码规范（现代 Go、三库兼容、`common/json.go` 封装、独立子模块编译、OWASP 认证安全、前端组件优先复用与 i18n 等）继续严格遵循 `AGENTS.md` 及对应规则文档。
   - 保留上游开源协议、版权归属与 `AGENTS.md` 中声明的受保护项目信息（不删改上游 `new-api` / `QuantumNous` 归属声明及 Go 模块路径）。

---

## 二、两条核心铁律

| 原则 | 核心要求 | 适用对象 |
| --- | --- | --- |
| **约束一：仅在唯一自研业务域（代理功能）按我方需求演进** | 我方自研范围严格收敛于**「代理商与下级精细化管理体系」**（自由添加代理、自开与管理下级、专属二级域名前缀、对下级极细粒度管控如额度/可用模型限制）及配套自有镜像发布链路；具体细则须待后续专项设计确认，禁止自行臆造规则；代码必须坚持**高隔离、低侵入**。 | 代理功能独立模块/数据表/路由/页面/配置、自有镜像与发布运维链路 |
| **约束二：非代理域与核心中转业务一律以上游为准（严禁发散）** | 除代理功能域与自有镜像发布链路外，**其他所有方面均须参考官方上游 `QuantumNous/new-api`**——特别是核心技术性中转业务、协议转换、渠道适配、计费结算、认证安全与通用底座能力；**严禁在非代理域发散自研，严禁随意魔改核心中转**，上游更新优先参考并同步。 | `relay/`、`relaykit/`、`tokenkit/`、`pluginkit/`、中转路由/分发、计费核心、认证安全核心及一切非代理通用功能 |

---

## 三、约束一细则：唯一自研业务域（代理功能）与低侵入规范

### 3.1 唯一自研业务域：代理商与下级精细化管理体系

本仓库**唯一允许开展业务自研的领域**为代理功能体系，核心目标包含以下 4 项能力：

1. **自由添加代理**：支持灵活新增、配置与维护代理主体。
2. **自开与管理下级用户**：代理能够为自己开设下级用户，并在自身权限范围内管理名下下级。
3. **专属二级域名前缀**：代理可设置自己的专属二级域名前缀，用于区分代理专属访问入口与归属上下文。
4. **下级细粒度管控**：代理商对下级具备非常细致的管理颗粒度（例如：调整额度、限制可使用模型等；其余具体管控维度与业务规则待后续专项设计明确）。

> **重要前提（待专项设计确认）**：以上 4 项仅界定自研业务域边界与核心方向。代理层级与权限边界、二级域名解析与站点展示策略、额度调整/划拨账务口径、下级精细管控的完整维度及优先级等**具体细则均待后续专项设计确认；开发前必须先对齐方案，严禁自行臆造业务规则或擅自扩展范围**。

此外，仅允许配套维护与本仓库自主交付直接相关的**自有容器镜像构建、发布流水线、仓库更新指向及运维部署配置**。

### 3.2 严格范围边界：非代理域不自研（Strict Non-Goal）

- **只做代理域，严禁发散**：除 3.1 节明确的「代理功能」业务域及配套自有镜像/发版运维链路外，**不在其他任何业务或技术领域开展自研**。
- **非代理域一律参考官方上游**：所有非代理功能需求、通用控制台/用户/令牌/日志/运营底座能力，以及核心技术性中转、协议转换、渠道适配、内置插件与计费安全能力，**全部以官方上游 `QuantumNous/new-api` 为基准**。
- **缺口处理原则**：若非代理域存在缺陷或能力缺口，优先等待/同步官方上游演进或向上游反馈，不得借机在非代理域引入偏离上游的定制分叉。

### 3.3 代理功能低侵入架构落地护栏

为确保代理功能演进与上游高频同步长期共存，代理体系实现必须严格遵守以下贴合 `new-api` 现有架构的落地护栏：

1. **数据模型与模块/路由/前端全隔离**
   - 代理主体、专属二级域名映射、代理-下级归属关系及下级细粒度策略（如可用模型限制、额度配额等），必须采用**独立数据表**与**独立后端文件/子包**（如独立命名的 `model/`、`service/`、`controller/`、`setting/`、`router/` 文件或独立子包）承载；前端页面与状态统一落在独立目录 `web/src/features/<agent-feature>/` 及独立路由文件下。
   - **严禁破坏上游 `users`、`tokens` 等核心表结构**（禁止改名、删列、修改既有约束或强行堆砌大量代理专属字段）；关联关系优先通过独立关系表/扩展表维护。
2. **外层轻量中间件与分发前 `FORK-MOUNT` 接入，零魔改中转与计费核心**
   - 专属二级域名识别、代理上下文解析、代理-下级归属校验，以及下级可用模型限制、额度/配额前置校验，必须通过**外层轻量中间件**（独立 `middleware/` 文件）或在 `router/api-router.go`、`router/relay-router.go`、`middleware/distributor.go` 等分发前置环节放置最小化 `// FORK-MOUNT: agent` 挂载点实现。
   - **严禁魔改** `relay/`、`relaykit/`、`tokenkit/`、`pluginkit/`、各上游渠道适配器（`relay/channel/`）以及上游核心计费与结算引擎；请求通过代理前置策略校验后，协议转换、渠道选择、流式转发与用量结算必须完整沿用上游原生主链路。
3. **代理额度调整/划拨严格遵守计费与三库事务规范**
   - 凡涉及代理与下级之间的额度调整、划拨、回收、余额校验或账务记录，设计与编码前**必须完整阅读并严格遵守** [.agents/rules/billing.md](./.agents/rules/billing.md) 中的所有计费安全不变量。
   - 所有涉及额度的读写与行锁必须满足 SQLite、MySQL >= 5.7.8、PostgreSQL >= 9.6 三库事务规范（统一使用 `model/` 既定的 `lockForUpdate(tx)` 等模式），严禁绕过事务边界或破坏上游账务一致性。

### 3.4 通用隔离与低侵入工程规范

代理功能及配套运维链路的工程落地，同时须遵循以下通用约束以将上游同步冲突降至最低：

1. **独立路由与配置前缀，支持开关控制**
   - 代理相关接口使用清晰的独立路由分组或路由前缀，专属配置项/环境变量使用统一且辨识度明确的自定义前缀。
   - 代理功能应默认具备明确的开关与权限控制，便于灰度启用、异常回滚以及同步上游后的快速隔离排障。
2. **上游公共入口仅保留最小化挂载点**
   - 对上游既有公共入口文件（如 `main.go`、`router/main.go`、`router/api-router.go`、`router/relay-router.go`、`middleware/distributor.go`、`model/main.go` 迁移列表、前端菜单与路由注册、根 `AGENTS.md` / `CLAUDE.md` 引用块等），仅保留最小挂载点（尽量控制在单行或数行注册调用），并在挂载点旁标注清晰的起止注释（如 `// FORK-MOUNT: agent`），严禁大面积重构或改写上游上下文代码。
3. **自有镜像与构建配置隔离**
   - 自有镜像构建、发布工作流与部署编排优先采用独立文件（例如新增自有 workflow 文件或 `docker-compose.override.yml` / 独立部署清单），避免直接大改上游原生 `.github/workflows/*.yml` 或 `docker-compose.yml`，以降低同步冲突并保留上游原始归属信息。
4. **前端组件复用与国际化强制完整**
   - 前端页面开发须遵循 `web/AGENTS.md` 的「先检索、再复用、最后新增」组件规范。
   - 前端所有新增或修改的面向用户文案，以及后端通过 `common.NewMessage` / `common.ApiErrorT` / `common.ApiSuccessT` 返回给前端展示的英文消息 key，均必须遵循 `.agents/skills/i18n-translate/SKILL.md` 技能，补齐全部 7 种语言（`en`、`zh`、`zh-TW`、`fr`、`ja`、`ru`、`vi`）。
5. **数据库多库兼容与非破坏性演进**
   - 自研数据持久化必须采用独立新表或向后兼容的增量演进，所有数据库模型、迁移、查询与锁逻辑严格遵循 `AGENTS.md` 的三库兼容要求（SQLite、MySQL >= 5.7.8、PostgreSQL >= 9.6）及三库实测验证门槛。

---

## 四、约束二细则：非代理域与核心中转业务以上游为准

### 4.1 核心技术性中转边界清单

除第三章明确界定的代理功能域（及自有镜像发布链路）外，其余全部能力均以官方上游 `QuantumNous/new-api` 为基准；其中以下目录与模块承载 `new-api` 的核心技术性中转、计费与安全能力，属于最高保护红线：

| 边界领域 | 对应代码路径（核心目录 / 文件） |
| --- | --- |
| **中转处理器与渠道适配** | `relay/`（含 `compatible_handler.go`、`claude_handler.go`、`gemini_handler.go`、`responses_handler.go`、`responses_request.go`、`responses_websocket.go`、`chat_completions_via_responses.go`、`audio_handler.go`、`image_handler.go`、`embedding_handler.go`、`rerank_handler.go`、`mjproxy_handler.go`、`alpha_search_handler.go`、`deepseek_tools_handler.go`、`relay_task.go`、`relay_adaptor.go`、`plugin_protocol.go`、`websocket.go`）、`relay/channel/`（各上游厂商适配器）、`relay/common/`、`relay/common_handler/`、`relay/constant/`、`relay/helper/`、`relay/requestplugin/` |
| **协议转换与计数独立模块** | `relaykit/`（`dto/`、`relayconvert/`、`reasonmap/`、`types/`）、`tokenkit/`、`dto/`、`constant/`、`types/` |
| **中转入口、路由、分发与调度** | `controller/relay.go`、`controller/responses_websocket.go`、`controller/plugin_protocol*.go`、`controller/task.go`、`controller/task_plugin*.go`、`controller/midjourney.go`、`controller/video_proxy.go`、`controller/image.go`、`router/relay-router.go`、`router/task-router.go`、`router/task-plugin-protocol-router.go`、`router/video-router.go`、`router/plugin-router.go`、`middleware/distributor.go`、`middleware/rate-limit.go`、`middleware/model-rate-limit.go`、`middleware/task_plugin.go`、`service/channel_select.go`、`service/channel_affinity.go`、`service/relay_error.go` |
| **插件运行时与内置任务插件** | `pluginkit/`、`pkg/jsplugin/`、`plugins/tasks/`（插件运行时契约与官方内置插件一律以上游为准，严禁魔改，且非代理域不自研插件） |
| **计费、额度结算与模型定价核心** | `pkg/billingexpr/`、`setting/billing_setting/`、`setting/ratio_setting/`、`setting/model_setting/`、`setting/task_pricing_setting/`、`common/quota_math.go`、`types/price_data.go`、`relay/request_billing.go`、`service/billing*.go`、`service/quota.go`、`service/text_quota.go`、`service/image_billing.go`、`service/tiered_settle.go`、`service/task_billing.go`、`service/responses_usage.go`、`service/token_counter.go`、`model/pricing*.go`、`model/model_pricing*.go`、`controller/pricing.go`、`controller/ratio_*.go`（触及本领域前必须完整阅读 `.agents/rules/billing.md`） |
| **认证、鉴权与安全核心** | `middleware/auth.go`、`middleware/access_token_routes.go`、`middleware/secure_verification.go`、`service/auth_session.go`、`service/auth_token.go`、`service/authz/`、`service/access_token_scope.go`、`controller/oauth.go`、`controller/passkey.go`、`controller/auth_session.go`、`controller/secure_verification.go`、`common/ssrf_protection.go`、`common/session_cookie.go`（同时须满足 `AGENTS.md` 中的 OWASP 强制安全要求） |

### 4.2 上游同步优先与禁止魔改红线

1. **上游演进优先参考与同步**：上游针对新模型/新协议适配、流式与多模态处理、WebSocket 协议、错误处理、计费精度、并发与安全问题做出的技术性修复或重构，应优先参考并同步上游实现，不得另起炉灶维护分叉协议实现。
2. **严禁随意魔改核心中转**：不得出于局部偏好、临时绕过或未经充分论证的优化随意修改上述核心中转、协议转换、计费结算与安全逻辑。
3. **紧急线上故障临时补丁规范（唯一例外）**：
   仅当线上出现阻塞性故障且上游尚未发布修复时，允许在核心中转路径中打临时补丁，且必须同时满足以下 4 条刚性要求：
   - **最小改动隔离**：改动范围收敛到最小函数/分支，严禁顺带改动上游周边逻辑或接口签名。
   - **强制追踪注释**：必须在补丁处添加统一格式注释，明确原因与退出条件：
     ```go
     // FORK-HOTFIX(YYYY-MM-DD): <简要说明线上故障原因> | upstream-tracking: <上游 issue/PR 链接或移除条件>
     ```
   - **严禁硬编码退化与过时补丁残留**：禁止引入拍脑袋的硬编码限制或过时兼容逻辑，防止同步上游后发生反向退化（历史教训：如硬编码 `int32` 额度上限限制正常大额结算、或保留旧版文件转发补丁覆盖上游原生新实现）。
   - **上游修复后第一时间移除**：一旦上游原生修复合入本仓库，必须在同次同步或紧随其后的清理提交中删除对应 `FORK-HOTFIX`，完全回归上游实现。

---

## 五、上游同步与冲突裁决清单

### 5.1 同步策略

- **优先按稳定 Release Tag 对齐**：日常同步以 `QuantumNous/new-api` 的稳定 Release Tag（或经验证的目标发布 Tag）为基准，避免频繁零散合入未验证的中间提交。
- **同步前盘点**：同步前记录当前基线 Tag、目标上游 Tag，并列出本仓库当前的自研提交与现存 `FORK-HOTFIX` 列表。

### 5.2 冲突裁决矩阵

在 `merge` / `rebase` 上游更新发生冲突时，按以下规则无歧义裁决：

| 冲突文件类型 | 裁决原则 | 具体操作 |
| --- | --- | --- |
| 我方代理功能自研独立模块、独立页面、独立配置、自有镜像与构建发布配置 | **保留我方（Ours）** | 保持我方实现，仅按需适配上游新增的公共类型或接口签名变化 |
| 核心中转、协议转换、渠道适配器、计费核心、认证安全核心、非代理通用功能、基础框架与第三方依赖 | **保留上游（Theirs）** | 直接采纳上游最新实现，严禁为保留旧补丁或非代理定制而回退上游修复 |
| 公共挂载点文件（`main.go`、`router/*.go`、`middleware/distributor.go`、`model/main.go`、前端路由/菜单、`AGENTS.md` / `CLAUDE.md` 顶部引用块） | **以上游为底 + 重挂我方最小挂载点** | 先完整接受上游结构，再将我方最小挂载点精准恢复到对应位置 |
| 历史 `FORK-HOTFIX` 临时补丁 | **逐条核验，已覆盖即删除** | 对照上游变更检查问题是否已原生解决；已解决的直接删除补丁，未解决的重新评估最小化移植 |

### 5.3 同步后必检清单

每次完成上游同步后，合入主分支前必须依次核对：

1. **热修清理复核**：全局检索 `FORK-HOTFIX` 与 `FORK-MOUNT`，确认所有已被上游覆盖的临时补丁均已删除，所有自研挂载点仍正确生效。
2. **独立 Go 模块校验**：若同步涉及 `relaykit/`、`tokenkit/` 或 `pluginkit/`，必须在对应子目录执行 `GOWORK=off go build ./...` 验证独立编译通过。
3. **后端编译与关键测试**：运行根模块构建及受影响核心包的测试，确认中转主链路与自研功能均无回归。
4. **前端与 i18n 校验**：在 `web/` 下确认类型检查、lint、构建及 7 种语言翻译键完整无缺漏。
5. **数据库兼容核验**：若涉及表结构、索引、迁移或 GORM 变更，按 `AGENTS.md` 要求在 SQLite、MySQL、PostgreSQL 场景下完成兼容性与幂等性验证。

---

## 六、提交与 PR 规范

1. **自研提交与上游同步提交严格分离**
   - 上游同步 PR/提交只包含上游代码对齐、冲突解决及必要的挂载点适配，**禁止夹带新的自研功能开发**。
   - 清理失效临时热修优先使用独立提交，便于审计与回溯。
2. **提交前缀约定**（便于后续 `git log` 筛选、`rebase` 与 `cherry-pick`）
   - 自研功能 / 修复 / 构建：`feat(fork): ...`、`fix(fork): ...`、`chore(fork): ...`
   - 紧急中转临时补丁：`hotfix(fork-relay): ...`（提交说明中必须注明故障原因、上游追踪与移除条件）
   - 上游同步对齐：`chore(sync): align with upstream <tag>`
   - 清理失效热修：`chore(fork): remove obsolete hotfix <name>`
3. **Code Review 必答检查项**
   - 改动是否严格落在**代理功能唯一自研域**（或自有镜像/发版运维链路）内？是否杜绝了非代理域发散自研？代理具体业务细则是否已先完成方案对齐而非自行臆造？
   - 代理实现是否做到了独立表/独立模块/独立路由/独立前端目录，以及外层轻量中间件与最小化 `FORK-MOUNT` 挂载点（未破坏上游 `users`/`tokens` 等核心表）？
   - 若改动触及代理与下级额度调整/划拨：是否已完整阅读并遵守 `.agents/rules/billing.md` 与 SQLite/MySQL/PostgreSQL 三库事务规范？
   - 若改动触及第四章所列核心中转/计费/安全路径：是否已确认上游无原生方案？是否严格满足 `FORK-HOTFIX` 的 4 项要求？
