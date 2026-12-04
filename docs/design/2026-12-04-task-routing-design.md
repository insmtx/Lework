# 任务自动归项目（opencode 判断）设计

- 日期：2026-12-04
- 范围：`backend/internal/agentd/handler`、`backend/internal/controlplane/api`、`frontend/packages/api`、`frontend/apps/mobile`
- 状态：已确认
- 决策者：产品（方向已确认）

## 1. 意图与背景

系统是强项目制：新建会话必须落在一个目录，目录决定会话归到哪个项目。
但用户的真实任务有两类：

- 临时小事（查一行日志、问个问题），不值得建项目，应该直接留在「我的目录」。
- 正经工作，属于已有项目，或者需要单独开一个项目。

现在首页把「我的目录」当成一个普通目标：所有从这里发出的任务都落默认目录，
归不进项目就进「未分组」。用户必须自己先判断该不该建项目，再手点「＋ 新建项目」，
这正是强项目制带来的负担。

这次让系统在**发送时**替用户判断一次：这条消息是留在默认目录、并入已有项目，
还是新建项目。判断由节点上的 opencode 完成（复用已有模型与凭据）。

## 2. 目标

1. 目标是「我的目录」/默认目录时，发送前自动判断并给出落点建议。
2. 临时任务零打扰：判断为「留在默认目录」时直接发送，不弹窗。
3. 需要动项目时（并入已有 / 新建）弹一次确认，用户可改项目名或强制留在默认目录。
4. 判断失败、超时、opencode 不可用一律回退默认目录，发送不中断。
5. 显式选过项目、跟进消息、定时任务、斜杠命令不参与判断。

## 3. 非目标 / 反目标

- 不新建数据库表，不保存判断历史；控制面不持有额外业务状态。
- 不把会话在目录间移动；判断必须发生在 `session.create` 之前。
- 不改 PC 控制面入口；只新增可复用的接口，移动端先接入。
- 不引入第二套模型配置或 API Key（不直连 provider）。
- 反目标：临时任务也被弹窗打断；判断失败导致消息发不出去；显式选择被路由覆盖。

## 4. 约束

- 移动端是一等公民，交互必须在手机上可完成。
- 判断必须走 opencode（用户的模型与凭据都在那里）。
- 节点 agent 一次只处理一个请求：判断期间该节点其他请求排队，超时必须短。
- 项目路径只能来自该节点 `project.list` 的结果，模型不能凭空给出目录。
- 新建项目名必须通过 agent 现有的 `validateProjectName` 规则。
- 显式项目选择是用户意图，优先级高于任何判断。

## 5. 方案与选择

### A. 节点侧 opencode 一次性判断（已选）

agent 新增 `task.route`：起一个临时 opencode 会话，把候选项目与任务文本交给模型，
要求只输出 JSON，等会话空闲后读最后一条回复、解析、删除临时会话。

- 复用节点上 opencode 的模型与凭据，无新增密钥。
- 与现有 `project.list` / `session.create` 同一条控制面 → agent 链路。
- 代价：多一次模型往返（秒级）、临时会话需删除、agent 串行处理会被占住。

### B. 控制面直连轻量模型

控制面配置一个 OpenAI 兼容 provider，直接做分类。

更快更便宜，但引入第二套凭据与配置，偏离「走一遍 opencode」，因此不选。

### C. 纯规则匹配

按关键词与项目名/目录模糊匹配。零成本，但判断不了意图，不满足需求，因此不选。

## 6. 交互

### 6.1 什么算「从我的目录发送」

不能用 `target.projectKey === null` 判断：OpenCode 会把会话目录登记成项目，
「我的目录」在第一次发过任务后可能被 `resolveInbox` 解析成项目，导致判断悄悄失效。
判断条件固定在**用户的显式选择**上：

```ts
shouldRouteTask =
  (selection?.projectKey ?? null) === null   // 没显式选具体项目；“我的目录”也算
  && !target.pendingName                     // 不是刚建好的待发项目
  && target.nodeID !== null
  && target.directory === projects.dirByNode[target.nodeID]  // 目标就是该节点的「我的目录」
  && effectiveEngine === "opencode"
  && !command
  && text.trim() !== ""
```

- 显式选中某个具体项目（`selection.projectKey` 非空）时永不判断，即使它的目录
  恰好等于「我的目录」。
- 「我的目录」位于某个仓库内部时，现有 `resolveInbox` 会把目标升级成该仓库，
  `target.directory` 与「我的目录」不同，因此不判断——这符合「我的目录就是那个仓库」。
- 候选项目里排除 canonical 等于该节点「我的目录」的项目，确认层不出现两个同样路径的选项。

### 6.2 发送流程

发送按钮的行为按目标分两种：

- 目标是某个具体项目：和现在完全一样，直接发送。
- 目标是「我的目录」：先调判断接口。
  - 结论 `inbox`：直接发送，无弹窗。
  - 结论 `project` / `new`：弹底部确认层。

确认层文案（示意）：

```
这个任务放哪？
(•) 继续「billing」            /work/billing
( ) 就放我的目录              /workspace
[发送]
```

新建项目时第一项变成可编辑的名字：

```
这个任务放哪？
(•) ＋ 新建项目  [my-app____]   /workspace/my-app
( ) 就放我的目录                /workspace
[创建并发送]
```

- 点「发送」才真正建会话；取消则保留草稿与附件。
- 判断期间发送按钮显示加载态，不允许重复点。
- 判断失败按 `inbox` 处理，不展示错误，用户无感。

## 7. 接口契约

### 7.1 控制面

`POST /api/tasks/route`

请求：

```json
{ "node_id": "n1", "directory": "/workspace", "text": "把 billing 的退款接口补上" }
```

响应（200）：

```json
{ "target": "inbox" }
{ "target": "project", "directory": "/work/billing", "name": "billing" }
{ "target": "new", "name": "billing-refund" }
```

- `directory` 必须是绝对路径，沿用 `handleCreateSession` 的校验。
- 先查节点能力 `task.route`，缺失返回 409 `capability_unavailable`，
  与现有 `session.create` 一致。
- agent 错误按现有 `writeAgentError` 透传。

### 7.2 节点 agent

`task.route` 参数：`{ "directory": "...", "text": "..." }`，返回同上。

实现要点：

1. 判断不在用户目录里跑：agent 在 `<workspace_root>/.lework/route` 建一个专用目录
   （0700），临时会话只落在这里。这样不会把用户的「我的目录」或某个项目登记成项目，
   也不会让模型碰到仓库文件。
2. `project.list` 取候选项目，保留 `canonical` 与末段名；排除 canonical 等于该节点
   「我的目录」的项目，再滤掉 router 目录自身；列表为空时直接返回 `inbox`。
3. 文本截断到 4000 字符后放进 prompt；prompt 明确要求「拿不准就选 inbox，
   只输出 JSON，不要使用工具」。
4. `CreateSession` → `Prompt` → `Wait` → `Messages(limit=20)`。一轮的正常结尾是
   `idle` 而不是 assistant（见 I0 结论），所以从后往前找最后一条 `Role == "assistant"`
   且 `Text` 非空的文本；最后一条 `idle` 的 `Outcome != "succeeded"` 时直接回退。
   不能用 `Messages(limit=1)`，那只会拿到 `idle`。
5. 解析规则：截取第一个 `{` 到最后一个 `}`，宽松解析；`target` 非法即回退。
6. `project.directory` 必须等于某个候选 `canonical`（`filepath.Clean` 后比较），
   否则回退 `inbox`；模型给不出合法名字（`validateProjectName` 不通过）时也回退。
7. 临时会话 id 登记到 handler 的 router 集合；runner 转发 OpenCode 事件时丢弃这些
   会话的事件，避免手机端把一次内部判断显示成新会话。`session.list` 排除 router
   目录的会话、`project.list` 排除 router 目录，作为兜底。
8. 用 `defer` 删除临时会话；删除失败只记日志，不影响结果。
9. 整个流程用 8 秒超时的 `context`；超时返回 `inbox` 而不是错误。
10. 临时会话使用目录默认模型，不新增模型配置。实测延迟或成本不可接受时再加
    `route_model` 配置项。

## 8. 发送流程（移动端）

```
点发送
  ├─ 目标是具体项目 / 斜杠命令 / 只有附件 / 引擎不是 opencode
  │     └─ 现有 sendToProject 直接发
  └─ 目标是「我的目录」
        ├─ POST /api/tasks/route
        │     ├─ 失败 / 超时 / target=inbox
        │     │     └─ 现有 sendToProject 直接发
        │     └─ target=project
        │           └─ 确认层 → 在 decision.directory 建会话并发首条消息
        └─ target=new
              └─ 确认层（名字可改）
                    └─ projects.createProject → 在返回的 canonical 建会话并发首条消息
```

- 判断发生在附件上传与建会话之前；判断失败不消费幂等键。
- 新建项目失败（例如目录已存在）显示错误并保留草稿，允许重试或改选「就放我的目录」。
- `target=new` 且 `createProject` 成功、建会话失败：把已创建的 `{name, canonical}`
  记成现有 `pendingProject` 选择，重试直接发往该目录，不再重复创建，也不留孤儿目录。
- 建会话失败同样保留草稿；不静默落到别的目录。

## 9. 组件与改动落点

| 位置 | 改动 |
|---|---|
| `backend/internal/agentd/handler/handler.go` | 注册 `task.route`；`RouteTask` 及 prompt/解析/校验 |
| `backend/internal/agentd/handler/route.go`（新） | 判断逻辑，纯解析函数可单测 |
| `backend/internal/agentd/handler/handler.go` `OpenCodeAPI` | 增加 `Wait`（客户端已有实现） |
| `backend/internal/agentd/handler/handler.go` `project.list` | 过滤 router 目录 |
| `backend/internal/agentd/handler/engine.go` `listSessionsMerged` | 排除 router 目录的会话 |
| `backend/internal/agentd/runner/runner.go` | 能力清单加 `task.route`；`forwardEvents` 丢弃 router 会话事件 |
| `backend/internal/controlplane/api/tasks.go`（新） | `POST /api/tasks/route`，按钮接线在 `api.go` |
| `frontend/packages/api/src/client.ts` | `routeTask(node, directory, text)` 与类型 |
| `frontend/apps/mobile/src/projects/model.ts` | 纯函数 `shouldRouteTask(...)` |
| `frontend/apps/mobile/app/index.tsx` | 发送前调用、确认层、加载态 |
| `frontend/apps/mobile/src/composer/send.ts` | 复用现有 `sendToProject`，参数传入最终目录 |

判断为 `new` 时复用现有的新建项目弹层形态，不另造一套创建接口。

## 10. 边界情况

| 情况 | 行为 |
|---|---|
| 显式选了具体项目 | 不判断，直接发（即使它的目录等于「我的目录」） |
| 首页默认项目已设置 | 目标是项目，不判断 |
| 「我的目录」本身在某个项目内 | `resolveInbox` 已把目标升级成该项目，不判断 |
| 引擎是 dsh / codex | 不判断，直接发 |
| 斜杠命令、只有附件、空文本 | 不判断，直接发 |
| 节点离线 / 缺 `task.route` 能力 | 不判断，按现有逻辑发送或禁用 |
| 项目列表为空 | 直接 `inbox` |
| opencode 未运行 | 回退 `inbox` |
| 模型返回的目录不在候选列表 / 名字非法 | 回退 `inbox` |
| 用户取消确认层 | 不发送，草稿与附件保留 |
| `createProject` 成功、建会话失败 | 记 `pendingProject`，重试直接发往该目录 |
| 跨节点 | 判断在目标节点上做，候选项目就是该节点的项目 |

## 11. 测试

- agent：假 `OpenCodeAPI` 驱动 `RouteTask`，覆盖三种结论、`idle` 结尾扫描、非法 JSON、
  非法目录、非法项目名、超时回退、临时会话被删除、router 事件被丢弃。
- 控制面：路由接口的请求校验、能力缺失 409、agent 错误透传。
- 移动端：`shouldRouteTask` 表驱动测试（项目 / 命令 / 附件 / 引擎 / 默认目录 /
  显式选中与「我的目录」同目录）；确认层到最终目录的解析函数单测。
- 不做完整端到端自动化；人工验收：临时任务不弹窗、项目任务弹窗、新建项目可改名、
  列表里不出现内部判断会话。

## 12. 已知限制与风险

- **延迟**：一次判断要等模型回一轮，可能 3–8 秒。用 8 秒超时兜底，失败回默认目录。
  如果体感太慢，后续把判断挪到输入时防抖预判，或改用更便宜的模型。
- **agent 串行**：判断期间该节点其他请求排队。个人单用户场景可接受；
  若一个节点要多用户并发，需要把判断移出串行分发路径。
- **成本**：每次从「我的目录」发新任务多一次模型调用。临时会话用完即删，但 token 照算。
- **模型质量**：判断错了用户还能在确认层改；误判为 `inbox` 的代价最小，所以不确定一律回退。
- **内部会话可见性**：opencode 仍会短暂存在一个内部会话。agent 侧已丢弃它的事件并从
  会话/项目列表过滤；如果未来有客户端直接读 opencode，会看到它。
- **无工具约束**：只靠 prompt 要求「不要使用工具」，没有会话级权限兜底。router 目录是
  空的，能造成的副作用有限；要更强约束需要给 `CreateSession` 传权限规则（当前客户端
  不支持，超出本次范围）。

## 13. 留给实现者的决定

- 判断 prompt 的具体措辞与 few-shot 例子。
- 是否在确认层同时展示模型给出的理由（默认不展示，界面保持短）。
- 超时值 8 秒是否合适，按实测调整。
- 实现前先用真实 opencode 验证两个假设：普通目录建会话是否出现在 `project.list`、
  删除会话后项目是否消失。验证结果只影响过滤是否必要，不改变整体方案。
