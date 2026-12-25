---
name: lework-ctl
version: 0.3.0
description: "Use when driving the lework control plane from a node shell with `lework ctl`: inspect this node, owner nodes, projects, and today's OpenCode tasks (including read-only cross-node daily summaries); create/list/update/delete/run scheduled OpenCode tasks (定时任务, 巡检, 日报/周报); and read run history or a run's final report text. Covers cadence syntax, --json envelope, exit codes, and destructive-operation safety."
metadata:
  requires:
    bins: ["lework"]
---

# lework ctl

`lework ctl` 以**本节点身份**调用控制面 `/api/ctl/v1`：只能操作本节点的项目与计划，只能管理自己 owner 名下的计划任务；可以只读列出 owner 名下全部节点并按日期跨节点汇总任务。计划任务到点后把 `instruction` 发给该节点上的 OpenCode 执行。

## 何时使用

- 用户说"每天 9 点 / 每隔两小时 / 每周一三五 … 让 OpenCode 做某事"→ `schedule create`
- 查看本节点、本节点项目、已有计划 → `meta` / `node` / `project list` / `schedule list`
- 列出 owner 名下所有节点 → `node list`
- 查看今天或某一天跑过哪些任务（哪些 OpenCode 会话有活动）→ `task list`；跨节点/跨项目汇总加 `--all-nodes`
- 修改、停用、立即试跑、删除计划 → `schedule update|run|delete`
- 不要用它做：节点认领/改名/删除、其他节点的写操作或管理、会话消息正文浏览、账号或偏好设置（服务端会 `forbidden`/`not_found`）

## 前提

- 同一 OS 用户下的 `lework agent` 正在运行：它写入节点凭证与控制面地址。
- 命令名是 `lework`；仓库内未安装时用构建产物 `./bundles/lework`。
- 不需要用户名密码，也不接受交互式输入。

## 连接解析顺序

| 项 | 优先级 |
|---|---|
| 控制面地址 | `--server` > 环境变量 `LEWORK_SERVER` > `$XDG_STATE_HOME/lework/control-plane.json`（默认 `~/.local/state/lework/control-plane.json`，由 agent 写入） |
| 节点凭证 | `--credential` > `~/.config/Lework/node.credential` > agent 配置同目录的 `node.credential`（如 `/etc/lework/node.credential`） |

全局参数：`--json`、`--dry-run`、`--timeout`（默认 15s；`schedule run` 未显式设置时用 2m）。

## 命令总览

```
lework ctl meta                          # API 版本、node_id、owner、scopes、features、warnings
lework ctl node                          # 本节点：ID/名称/系统/agent 版本/在线/最后心跳
lework ctl node list                     # owner 名下全部节点（只读，含在线状态）
lework ctl project list                  # 本节点项目：KEY、路径、VCS
lework ctl task list [--date 2026-12-06] [--project KEY] [--all-nodes]  # 某天有活动的任务（默认今天）
lework ctl schedule list [--project KEY]
lework ctl schedule get ID
lework ctl schedule create --project KEY --name NAME --instruction TEXT
                           (--every 2h | --daily 21:00 | --weekly "mon,wed 09:00")
                           [--timezone Asia/Shanghai] [--notify always|keyword] [--keyword X]
lework ctl schedule update ID [--name|--instruction|--timezone|--every|--daily|--weekly|
                               --enable|--disable|--notify|--keyword]
lework ctl schedule delete ID
lework ctl schedule run ID               # 立即触发一次，返回 Run
lework ctl schedule runs ID [--limit N]  # 触发历史，新的在前（默认 10，最多 100）
lework ctl schedule output ID [--run RUNID]  # 运行会话的最后一条助手回复（默认最近一次运行）
```

## 频率语法

- `--every N`：`m|h|d` 单位，范围 **5m ~ 7d**（如 `90m`、`2h`、`1d`）。首次触发 = 创建时间 + 间隔，不立即跑。
- `--daily HH:MM`：每天固定时刻。
- `--weekly "days HH:MM"`：`sun,mon,tue,wed,thu,fri,sat` 逗号分隔，如 `"mon,wed 09:00"`。
- 三者与 `--enable/--disable` 各自互斥；`update` 至少要给一个参数。
- `--timezone` 是 IANA 名称（如 `Asia/Shanghai`），缺省用服务端时区；非法时区由服务端拒绝。
- `--notify keyword` 必须同时给非空 `--keyword`；缺省 `always`。

## 典型工作流

```bash
# 1. 先确认身份与能力
lework ctl meta
lework ctl project list --json

# 2. 建计划：每两小时检查当天日记是否提交
lework ctl schedule create --project demo --name 日记巡检 \
  --instruction "检查今天的日记是否提交，没有就提醒我" \
  --every 2h --timezone Asia/Shanghai --notify keyword --keyword 未提交

# 3. 用 JSON 拿 ID，供后续脚本复用
lework ctl schedule create ... --json | jq -r '.data.id'

# 4. 改频率 / 暂停 / 试跑
lework ctl schedule update sch_1 --daily 21:00
lework ctl schedule update sch_1 --disable
lework ctl schedule run sch_1

# 5. 任何写操作先预演请求（不需要 server/凭证）
lework ctl schedule delete sch_1 --dry-run
lework ctl schedule delete sch_1
```

## 日报 / 周报场景

```bash
# 建一条日报：每天 21:00 汇总当天进展
lework ctl schedule create --project demo --name 日报 \
  --instruction "汇总今天完成的工作与待办，输出 Markdown 日报" \
  --daily 21:00 --timezone Asia/Shanghai --notify always

# 先看今天实际跑了什么（人直接开的会话也算），再核对定时计划
lework ctl task list
lework ctl task list --json | jq -r '.data[] | [.updated_at, .project_key, .outcome, .title] | @tsv'

# 汇总 owner 名下所有节点与项目的一天
lework ctl node list
lework ctl task list --all-nodes --date 2026-12-07 --json | jq -r '.data[] | [.node_id, .updated_at, .project_key, .outcome, .title] | @tsv'

# 核对今天是否跑过、状态与失败原因（新的在前）
lework ctl schedule runs sch_1 --limit 7

# 读取最近一次的最终回复；stdout 只有正文，可直接落成文件
lework ctl schedule output sch_1 > reports/daily-2026-12-07.md

# 查看某次历史运行所用会话的最新回复（ID 来自 runs）
lework ctl schedule output sch_1 --run 42
```

闭环边界（不要向用户承诺做不到的事）：

- 触发时账号下没有在线节点、或错过宽限期 → 本次记 `skipped`，**不补跑**。笔记本合盖时段的日报会丢，需在 `runs` 里确认。
- `runs` 只记录下发结果（`sent`/`failed`/`skipped`），**不代表执行已完成**；完成状态看会话与推送通知。
- `output` 返回该次运行所用**会话**的最后一条助手回复，不是运行当时快照。计划复用同一会话，所以 `--run` 旧记录也会显示会话最新回复；回复为空说明该轮可能仍在执行。完整会话内容用控制面界面查看。
- 推送通知正文最多约 120 字，长日报/周报需要点开查看。
- 定时会话可以复用同一计划的旧会话，长期运行会让上下文持续增长；把指令写成"最后输出完整正文"，避免结尾的客套话覆盖报告内容。

## 输出契约

- 默认输出是给人看的中文文本/表格，**不保证稳定**，不要拿它做脚本解析。
- `--json` 输出稳定信封，成功、失败都是同一形状，且失败时 stdout 仍是合法 JSON：

```json
{"schema":"v1","ok":true,"data":{...}}
{"schema":"v1","ok":false,"error":{"code":"forbidden","message":"..."}}
```

- 判断成功用 `ok == true`（或退出码 0），不要看 HTTP 式 `code`。
- `error.code` 固定集合：`unauthenticated`、`forbidden`、`not_found`、`invalid_argument`、`conflict`、`unavailable`、`unsupported`、`internal`、`node_unclaimed`。
- `schedule` 的 `data` 字段：`id`、`project_key`、`name`、`instruction`、`timezone`、`cadence`(`interval|daily|weekly`)、`days_of_week`、`hour`、`minute`、`interval_minutes`、`enabled`、`notify_mode`、`notify_keyword`、`next_run_at`、`last_run`（`id/trigger/status/at/node_id/session_id/error`）。
- `schedule delete --json` 返回 `{"id":"..."}`；`schedule run --json` 返回一次 `Run`；`schedule runs --json` 返回 `Run` 数组（新的在前）。
- `schedule output --json` 返回 `{run_id,status,at,node_id,session_id,reply}`；`reply` 保留换行与 Markdown 格式。
- `node list --json` 返回 `Node` 数组：`id`、`name`、`os`、`arch`、`agent_version`、`connected`、`last_seen`；不包含节点凭证。只读列出 owner 名下节点，个别节点离线不影响其余结果。
- `task list --json` 返回 `Task` 数组（按 `updated_at` 倒序）：`id`、`node_id`、`title`、`project_key`、`directory`、`engine`、`outcome`、`running`、`created_at`、`updated_at`。任务就是顶层会话，不含子代理会话。`--all-nodes` 合并 owner 名下所有节点/项目的任务；个别节点离线时跳过，全部不可达才报 `unavailable`。
- 除 `meta` 外，CLI 每次先请求 `/meta` 校验必需 features：增删改查需要 `projects`、`schedules`、`run`，`runs` 需要 `runs`，`output` 需要 `output`，`task list` 需要 `tasks`，`node list` 与跨节点任务需要 `nodes`；缺失就本地报 `unsupported`，不会盲发。

## 退出码

| 码 | 含义 |
|---|---|
| 0 | 成功 |
| 1 | 其他错误（网络、地址文件损坏、服务端 internal 等） |
| 2 | 用法错误（参数缺失/互斥、未知子命令；地址文件不存在也归这里） |
| 3 | 未认证（无凭证、`unauthenticated`、`node_unclaimed`） |
| 4 | 禁止（`forbidden`） |
| 5 | 不存在（`not_found`，如 project key、计划 ID、run ID 不对，或该次运行没有会话） |
| 6 | 冲突（`conflict`） |

## 安全规则

1. `schedule delete` 与 `schedule run` 无二次确认：执行前先跟用户确认目标 ID，危险操作先用 `--dry-run` 看请求。
2. `create` 与手动 `run` 没有幂等键：超时重试可能建出重复计划或重复触发；定时触发按「计划 + 到点」去重。重试前先 `schedule list` / `runs` 核对。
3. 不打印、不回显节点凭证；不要把 `--credential` 的内容写进日志或回复。
4. `instruction` 会原样发给 OpenCode 执行，避免把密钥等敏感信息拼进指令。
5. `meta.warnings` 若出现弃用/版本提示，要转达给用户。

## 常见错误对照

| 现象 | 处理 |
|---|---|
| `no node credential at ...`（退出 3） | 用与 `lework agent` 相同的 OS 用户运行，或 `--credential PATH` |
| `control plane address not found`（退出 2） | 启动 `lework agent`，或 `--server URL` / `LEWORK_SERVER` |
| `node_unclaimed`（退出 3） | 节点尚未被账号认领，先完成认领 |
| `project not found`（退出 5） | 先 `project list` 拿准确 key；计划不能建在别的节点项目上 |
| `nothing to update`（退出 2） | `update` 至少给一个修改参数 |
| `schedule has no runs` / `run has no session`（退出 5） | 计划还没触发过，或最近一次是 `skipped`/`failed` 没建会话；用 `runs` 核对 |
| `run belongs to another node`（退出 4） | 该次运行在别的节点执行；到执行节点上读 `output` |
| `node is offline`（退出 1，`unavailable`） | 执行节点当前不可达，稍后重试或先 `ctl node` 确认在线 |
| `server lacks required features` | 服务端过旧或非 lework 控制面，升级服务端 |
| `unsupported base URL scheme` | 地址只接受 http(s)（agent 发布的 ws(s) 会被自动转换） |
