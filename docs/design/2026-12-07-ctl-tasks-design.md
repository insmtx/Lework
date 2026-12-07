# ctl 任务查询设计（2026-12-07）

## 背景与目标

`lework ctl` 目前只能看节点、项目与定时计划。实际跑的「任务」是 OpenCode/Codex
会话：今天有活动的会话远多于定时计划的触发记录。控制面浏览器面已经能通过
`GET /api/sessions?node=X` 拿到会话，但 ctl 面没有对应入口，脚本和手机无法复用。

目标：新增一条只读能力，让节点上的 `lework ctl` 一次列出本节点某一天跑过的任务，
默认今天；字段与 OpenCode 会话列表一致（标题、项目、目录、状态、时间、会话 ID）。

## 非目标

- 不做跨节点聚合；仍以「本节点」为作用域。
- 不读会话消息正文；`task output` 另做。
- 不改浏览器界面与手机端；它们继续用 `/api/sessions`。
- 不做任务创建、删除、停止。

## 方案

选定 **A：新增 `/api/ctl/v1/tasks` + `lework ctl task list`**。

- 服务端复用 agent 的 `session.list`（不带 `directory` 时返回该节点全部顶层会话，
  已合并 OpenCode 与 Codex），在控制面按时间窗与项目过滤后返回。
- 不把过滤放在 CLI：手机端、脚本以后可直接调 API，语义只实现一次。
- 被否方案 B（CLI 透传后自行过滤）会让「今天」的逻辑散落在每个客户端。

## 接口

### 服务端

`GET /api/ctl/v1/tasks`

| 参数 | 说明 |
|---|---|
| `since` | RFC3339，可选；只返回 `updatedAt >= since` 的任务 |
| `until` | RFC3339，可选；只返回 `updatedAt < until` 的任务 |
| `project` | 可选，项目索引 key；按 `project_key` 过滤 |

- 鉴权：节点凭证，新增作用域 `task.read`，接入 `CtlAllowed` 与 `meta.scopes`。
- `meta.features` 新增 `tasks`。
- 流程：`session.list` → 用项目索引补 `project_key` → 过滤 → 按 `updatedAt` 倒序。
- 时间用调用方传入的绝对时间窗，避免控制面与节点时区不一致时「今天」算错；
  CLI 负责按本机时区算出当天 `since`/`until`。
- 错误：`since`/`until` 非法 → 400 `invalid_argument`；`project` 不在项目索引 →
  404 `not_found`；节点离线 → 503 `unavailable`。

### 返回

`ctlapi.Task`：

```json
{
  "id": "ses_...",
  "title": "PC 端模型管理在哪",
  "project_key": "...",
  "directory": "/root/go/src/lework",
  "engine": "opencode",
  "outcome": "succeeded",
  "running": false,
  "created_at": "2026-12-07T19:24:00+08:00",
  "updated_at": "2026-12-07T19:24:31+08:00"
}
```

为拿到 `created_at`/`outcome`，`opencode.Session` 增加这两个字段并在
`UnmarshalJSON` 里解析，`sessionView` 同步透出；纯增量，浏览器现有字段不变。
Codex 侧没有对应值时留空或零值。

### CLI

```bash
lework ctl task list                    # 今天
lework ctl task list --date 2026-12-06
lework ctl task list --project KEY
lework ctl task list --json
```

- `--date` 默认本机今天，格式 `YYYY-MM-DD`，本地校验，非法退出 2。
- 人类输出表格：时间、项目、状态、标题；今天新建的任务加 `新` 标记。
- 走现有 `ensureMeta` 校验 `tasks` 能力；`--dry-run` 打印 GET 请求。
- 时间用本机时区展示。

## 测试

- API：时间窗过滤与倒序、`project` 过滤、未知项目 404、非法时间 400、
  未授权 403、`meta.features`/`scopes` 含新值。
- agent：`Session.UnmarshalJSON` 解析 `created`/`outcome`。
- CLI：`--date` 校验、请求参数、表格与 `--json` 输出、缺 feature 时 `unsupported`。

## 风险

- `session.list` 每次返回节点全部会话（当前约 475 条），控制面内存过滤；单用户
  规模可接受，会话数量级再涨时改为 agent 侧过滤。
- 「今天」以运行 ctl 的机器时区为准；跨时区用户需要显式 `--date` 或直接传
  `since`/`until`。
