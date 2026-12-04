# lework ctl：让 OpenCode 反向控制控制面

- 日期：2026-12-04
- 范围：`backend/cmd/lework/`、`backend/internal/controlplane/{authz,api,store,schedule}`、`backend/internal/ctlclient/`、`backend/internal/agentd/`（只发布控制面地址）
- 状态：待确认

## 1. 意图与背景

用户在对话框里说"每隔两小时检查一下今天的日记是否提交"，希望 OpenCode 自己把这个定时计划纳入 lework 的计划任务，而不是切到计划面板手填表单。

控制面目前只支持 OpenCode 主动上报（`hello`/`heartbeat`/`event`），没有让节点上的 agent 反过来调用控制面能力的通道。本设计用 **CLI + 节点凭证** 建立这条通道：OpenCode 有 shell，能直接执行 `lework ctl ...`。

不采用 MCP server 与 OpenCode 插件，原因：两者都需要在 agent 与 OpenCode 之间再搭一层 RPC；CLI 复用已有的 `lework` 二进制、已有的节点凭证与 OpenCode 自带的 bash 权限确认，改动最小。MCP 后续可以用同一套 `ctlclient` 包薄包一层。

## 2. 目标

1. 节点上的 `lework ctl` 能以**节点身份**调用控制面，只能操作本节点与 owner 名下的资源。
2. 计划任务可从 CLI 完整增删改查、立即执行。
3. "每隔 N 分钟/小时"能落成计划（今天只有 daily/weekly，需补 `interval`）。
4. 机器可读输出稳定，供 OpenCode 与后续 MCP 复用。
5. 接口从第一天起就有版本与能力协商，为将来"旧节点连新控制面、新 CLI 连旧控制面"留出明确做法。

## 3. 非目标 / 反目标

非目标：

- 不做 MCP server / OpenCode 插件（后续可包 `ctlclient`）。
- 不做用户名密码登录、不做交互式提示、不做 CLI 配置文件。
- 不做跨节点浏览、节点认领/删除、设备管理、偏好设置。
- 不做流式/SSE、不做附件与引擎选择。
- 不迁移旧 `/v1` 自动化。
- 不加新的认证表（先用节点凭证；独立受限令牌留到 Permission 方案 B 再说）。

反目标（做到即失败）：

- 节点凭证变成"隐形管理员"：任何一条 CLI 命令都能删节点或看别人的计划。
- 控制面为 CLI 复制一套业务逻辑，与浏览器 API 各算各的。
- CLI 输出把人类表格当契约，或把 `--json` 的字段当可随意改名。
- 服务器升级后旧 CLI 静默做错事（例如把不认识的 cadence 当成 daily 发出去）。

## 4. 约束

- 控制面默认只监听回环；远端节点必须显式 `--listen` 且用 TLS。节点凭证是长期 bearer secret，明文 HTTP 不可接受。
- 节点凭证只在 `/api/ctl/v1/**` 上被接受，浏览器 `/api/**` 的认证顺序与语义不变。
- 未知身份必须 fail closed（`authz.NodeAllowed` 现有风格）。
- 库代码不 `panic`、不 `os.Exit`、不依赖 `lifecycle`；进程退出只属于 `cmd/`。
- 日志不出现凭证、prompt 正文、回复正文。

## 5. 方案

### A. 复用节点凭证 + 新增 `lework ctl` 命名空间（已选）

- 认证：CLI 读本机 `node.credential`，按 `Authorization: Bearer <token>` 调用 `/api/ctl/v1`。服务端把它解析成 `KindNode` 主体，并映射到该节点的 owner 账号。
- 协议：普通 HTTP/JSON，一个统一响应信封。不新增 WSS 反向帧。
- 权限：单一判定表，节点只能碰自己的东西。
- 版本：`/api/ctl/v1` + `GET /meta` 能力协商。

选它的原因：没有新凭据、没有新表、没有新传输；重配对即轮换；OpenCode 的 bash 权限确认天然成为"模型想执行命令先问你"的确认层。共享节点场景的边界（agent 以 owner 身份行事）在 §6 明确写出。

### B. 独立受限 CLI 令牌

更细的作用域与过期，但要多一张表、签发/吊销 UI 与轮换流程。本设计保留扩展点：`KindNode` 的作用域判定集中在一个函数里，将来加 `KindCtlToken` 只需接一行。

### C. MCP server / 插件

工具 schema 更好，但需要再做一层 RPC 与配置注入。不选，等 CLI 稳定后包一层。

## 6. 身份与权限

### 6.1 主体

```
Principal{Kind: "node", NodeID: "node_x", UserID: "<owner user id>"}
```

- 节点凭证只在 `agents` 握手与 `/api/ctl/v1` 两种场景出现；后者用新增的 `LookupNodeByCredential` 查询。
- 节点没有 owner（历史未认领）→ 401 `node_unclaimed`，不允许以匿名身份操作。
- 共享节点：agent 以 **owner** 身份行事。owner 变更后，历史计划仍归旧 owner（记录在案，不迁移）。

### 6.2 作用域表（服务端唯一判定入口 `authz.CtlAllowed`）

| 操作 | node 主体 |
|---|---|
| `node.read`（仅自己） | 允许 |
| `project.read`（仅自己节点上的项目） | 允许 |
| `schedule.read` / `schedule.write` / `schedule.run` | 允许，但仅限本节点、owner 名下 |
| `node.write`（认领/删除/改名） | 拒绝 |
| `device.*` / `preference.*` / `admin.*` | 拒绝 |
| 其他未列出的操作 | 拒绝（default deny） |

`IsAdmin()` 对 `KindNode` 必须为 false。

### 6.3 纵深防御

1. 服务端作用域表（真正的边界）。
2. OpenCode 的 bash 权限确认：模型执行 `lework ctl` 前由用户放行。
3. CLI 侧不含任何提权命令，`--server` 只接受 http(s)。

## 7. 接口

### 7.1 前缀与信封

`/api/ctl/v1/**`。成功：`{"data": ...}`；失败：`{"error":{"code":"forbidden","message":"..."}}`。

错误码固定集合：`unauthenticated`、`forbidden`、`not_found`、`invalid_argument`、`conflict`、`unavailable`、`unsupported`、`internal`。

HTTP 状态与错误码一一对应；`message` 只给人类看，CLI 与模型只依赖 `code`。

### 7.2 端点（v1）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/meta` | `api_version`、`server_version`、`node_id`、`owner`、`scopes[]`、`features[]`、`warnings[]` |
| GET | `/node` | 本节点信息 |
| GET | `/projects` | 本节点上的项目（key/名称/路径） |
| GET | `/schedules?project=` | 列表 |
| POST | `/schedules` | 创建 |
| GET | `/schedules/{id}` | 详情 |
| PATCH | `/schedules/{id}` | 局部更新 |
| DELETE | `/schedules/{id}` | 删除 |
| POST | `/schedules/{id}/run` | 立即执行一次 |

实现上复用现有 `store` 方法与调度器 `RunNow`，不复制业务规则。现有浏览器 handler 与 ctl handler 共用一个内部 service 函数（入参：`userID`、`nodeID`、payload），避免两套校验。

### 7.3 计划模型（新增 interval）

`store.Schedule` 增加：

- `cadence = "interval"`
- `IntervalMinutes int`（5..10080，30 天上限）

约束：

- `interval` 时 `days_of_week` 必须为空、`hour/minute` 必须为 0，否则 `invalid_argument`。
- 首次触发 = 创建时间 + 间隔（不立即跑）。
- 之后以 `NextRunAt` 为锚点：`next = prev + ceil((now-prev)/interval) * interval`，**不补跑、不漂移**；超过宽限期照旧记 `skipped`。
- `NextOccurrence` 增加 interval 分支；daily/weekly 逻辑不变。

CLI 语法：`--every 2h` / `--every 90m`，同时保留 `--daily 21:00`、`--weekly mon,wed 09:00`。三者互斥。

## 8. CLI 契约

### 8.1 命令树

```
lework ctl meta                     # 版本、能力、身份
lework ctl node                     # 本节点
lework ctl project list [--json]
lework ctl schedule list [--project KEY] [--json]
lework ctl schedule get ID [--json]
lework ctl schedule create --project KEY --name NAME --instruction TEXT (--every 2h | --daily HH:MM | --weekly mon,wed HH:MM) [--notify always|keyword] [--keyword X] [--json]
lework ctl schedule update ID [--name|--instruction|--every|--daily|--weekly|--enable|--disable|--notify|--keyword] [--json]
lework ctl schedule delete ID [--json]
lework ctl schedule run ID [--json]
```

刻意不做：别名、`-f` 配置、环境变量里的命令、交互式确认、shell 补全。人类输出不承诺稳定；`--json` 承诺。

### 8.2 全局参数

- `--server URL` > `LEWORK_SERVER` > agent 发布的 `$XDG_STATE_HOME/lework/control-plane.json`（新增，权限 0600，内容 `{"url": "..."}`）。
- `--credential PATH` > 默认 `~/.config/Lework/node.credential`（复用 `agentd/credential` 的路径规则）。
- `--timeout`（默认 15s，`run` 单独 2m）。
- `--json`、`--dry-run`。

### 8.3 输出与退出码

`--json` 输出：`{"schema":"v1","ok":true,"data":...}` 或 `{"schema":"v1","ok":false,"error":{"code":"forbidden","message":"..."}}`。

退出码：`0` 成功；`2` 用法错误；`3` 未认证；`4` 禁止；`5` 不存在；`6` 冲突；`1` 其他。

### 8.4 客户端行为

- 每次启动先 `GET /meta`；缺 `api_version` 或 `features` 缺必需项 → 明确报错，不猜测。
- 反序列化忽略未知字段；未知错误码按 `internal` 处理并原样打印 `message`。
- 请求头 `X-Lework-Client: ctl/<version> <os>/<arch>`，服务端记录用于日志与将来的最低版本限制。

## 9. 向前兼容规划

本轮明确允许破坏性变更，但把"以后必须兼容"的机制先定下来：

| 场景 | 约定 |
|---|---|
| 新服务端 + 旧 CLI | v1 只做**加法**：新增字段、新增 `features`、新增端点。不删除、不改字段语义、不改错误码含义。旧 CLI 忽略未知字段即可继续工作。 |
| 新 CLI + 旧服务端 | CLI 只看 `meta.features`，必需能力缺失就停在本地并给出可读错误；不用"猜参数兼容"兜底。 |
| 必须破坏时 | 新增 `/api/ctl/v2`，v1 原样保留至少两个 minor 版本；`meta.warnings` 里给出弃用提示，CLI 打印到 stderr。 |
| 命令树 | 命令与 flag 只增不改；语义改变等于新命令。`--json` 的 `schema` 随 v2 升为 `v2`，与 API 版本同步。 |
| 最小版本 | 将来若必须拒绝过旧客户端，服务端按 `X-Lework-Client` 返回 `unsupported`，CLI 提示升级；不静默降级。 |

这条规划的意义：v1 的**形状**（信封、错误码、作用域、`meta` 协商）现在定死，之后再加字段/端点/版本都不需要动 CLI 的核心逻辑。

## 10. 文件布局

- `backend/internal/ctlclient/`：HTTP 客户端、信封类型、错误映射、`Meta` 校验。CLI 与将来的 MCP 共用。
- `backend/cmd/lework/ctl.go`：cobra 命令树，只做参数解析与输出格式化。
- `backend/internal/controlplane/api/ctl.go`（或 `api/ctl/` 子包）：`/api/ctl/v1` 路由、节点认证中间件、复用 service 函数。
- `backend/internal/controlplane/authz/ctl.go`：`KindNode` 解析入口与 `CtlAllowed` 表。
- `backend/internal/controlplane/store/schedules.go`、`schedule/next.go`：interval 字段与计算。
- `backend/internal/agentd/`：启动成功、拿到控制面地址后写 `control-plane.json`。
- `backend/pkg/messaging/`：若信封要与 agent 共用则放这里；否则留在 `ctlclient`，避免过早抽象。

## 11. 交付顺序

0. **interval cadence**（store、`NextOccurrence`、API 校验与视图、移动端/网页展示）。没有它"每隔两小时"无法成立。
1. **认证**：`KindNode` 解析 + `CtlAllowed` + `/api/ctl/v1/meta`；先把"节点凭证只能走 ctl"钉死。
2. **只读端点**：`node`、`projects`、`schedule list/get`，配 CLI 的 `meta/project list/schedule list`。
3. **写端点 + 复用 service**：create/update/delete/run。
4. **agent 发布控制面地址** + OpenCode 侧说明：agent 启动 OpenCode 时通过配置注入一段"lework 控制面操作"说明（`instructions`），让模型知道 `lework ctl` 的存在与用法。
5. **（后续）MCP**：`ctlclient` 包一层，不改服务端。

## 12. 测试

- `authz`：`KindNode` 的 default-deny 表；节点 A 的凭证不能读/写节点 B 的计划；未认领节点 401。
- `api/ctl`：每个端点的参数校验、404 与 403 区分、`meta` 的 features。
- CLI：`httptest` 假服务端，断言退出码与 `--json` 输出；`--dry-run` 不发请求。
- `next`：interval 的锚定、跨过多个窗口只跳不补、DST 不适用但时区仍要生效。
- 集成：真节点凭证 → 创建 → 列表 → 立即执行，验证 `user_id` 落在 owner 上。
- 安全回归：浏览器 `/api/**` 带节点凭证仍然是 401。

## 13. 开放问题

1. 共享节点的 owner 与 member 各自有同名项目的计划：CLI 只能看到 owner 的，是否需要让 member 用自己的令牌走 CLI？（属于方案 B）
2. `POST /schedules` 是否要 `Idempotency-Key`，避免模型重试建出两条。倾向 v2 再加。
3. OpenCode `instructions` 配置项的实际写法需在实现阶段核对上游文档。
