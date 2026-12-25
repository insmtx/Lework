# 项目级逻辑归档设计（2026-12-24）

## 背景

有些项目已经永久过期，不再需要日常关注，但之后可能还要翻出来参考（会话、文件、
计划历史）。会话级归档已经存在；项目级需要同样的逻辑标记，并让后端各条日常链路
认识这个标记，避免过期项目继续参与定时计划和今日任务。

## 目标

- 给项目增加按账号隔离的逻辑归档标记，可归档、可取消归档，不删除任何数据。
- 归档项目仍可正常查看、打开会话、读写文件，作为历史参考。
- 项目列表里归档项排在未归档之后（沉底），并带 `archived` 字段。
- 归档项目不再参与日常任务：
  - 定时计划到点跳过并推进下一次时间；归档期间不能新建计划或立即运行。
  - `ctl task list` 默认过滤归档项目的会话；显式指定项目时仍可查。
- 已有的项目合并（`project.merge.`）结果对归档判定同样生效。

## 非目标

- 不删除项目、会话、文件或计划；不做自动过期判断。
- 不做批量归档或自动过期；Web 与手机端只提供单项目的归档/取消归档入口与已归档分区。
- 不过滤浏览器 `/api/sessions`，保证归档项目详情页和会话仍可打开参考。
- 不做跨设备实时推送；其他设备下次拉取项目/任务时看到新状态。

## 方案

### 考虑过的做法

1. **复用 `preferences` 键值（放弃）**：键 `project.archived.<key>`，改动最小，但把
   结构化项目偏好塞进通用键值表，与已有的 `project_preferences` 重复。
2. **在 `ProjectPreference` 加字段（采用）**：`project_preferences` 已经按账号隔离，
   存主节点与别名；加 `Archived bool` 是自然扩展。GORM AutoMigrate 自动加列，
   不需要新表或手写迁移。
3. **新建归档表 + 专用接口（放弃）**：多一张表、迁移和鉴权，个人偏好标记不值得。

### 存储

- `store.ProjectPreference` 增加 `Archived bool`，列标签带默认值（`not null;default:false`），
  旧库升级后已有行为 false。
- 新增 `SetProjectArchivedFor(ctx, userID, projectKey, archived)`：首次建行；已存在时
  只更新 `archived` 与 `updated_at`，保留 `primary_node_id` 与 `alias`。
- 读取沿用 `ListProjectPreferencesFor`；归档判定同时参考 `project.merge.` 合并映射，
  支持归档合并后的项目卡或来源 key。
- 把 `project.merge.` 的加载/解析移到共享包（如 `projectpref`），供 API 与调度器复用，
  避免两处规则漂移。

### 接口

- 新增 `PUT /api/projects/{key}/archived`，请求体 `{"archived": true|false}`。
  - 与设置主节点相同的可见性校验：未知项目或不可见节点回 404。
  - 成功回 204；取消归档写 false。
- `GET /api/projects`：`projectView` 增加 `archived`；已归档项排在未归档之后，其余排序不变。
- `GET /api/ctl/v1/projects`：`ctlapi.Project` 增加 `archived`；已归档项同样沉底。
  `lework ctl project list` 人类输出增加归档标记列，`--json` 自然包含字段。
- 新增 `PUT /api/ctl/v1/projects/{key}/archived`（能力 `project-archive`，作用域
  `project.write`）；`lework ctl project archive KEY` / `unarchive KEY` 调用它。

### 日常任务过滤

- `GET /api/ctl/v1/tasks`：加载当前账号的项目归档状态；请求未指定 `project` 时跳过
  已归档项目的任务；显式 `--project` 过滤时仍返回，便于参考。
- 浏览器 `/api/sessions` 不过滤；归档项目仍可打开。

### 定时计划

- 调度器 `RunDue`：领取租约后检查计划所属项目是否已归档；已归档则以当前到点计算
  下一次时间并推进，清空租约，不写触发记录、不补跑。取消归档后按原计划恢复。
- 需要新增一个仅推进 `next_run_at` 并清空租约的 store 方法，不改 `last_run_at`。
- `RunNow` 与新建计划（浏览器/ctl）对归档项目返回冲突错误（`project_archived`）；
  已有计划可照常停用/删除，不受影响。

## 测试

- store：archived 字段读写；设归档不覆盖主节点/别名；取消归档生效。
- 项目 API：归档/取消归档；未知项目 404；列表返回 `archived` 且沉底。
- ctl：项目列表带 archived；归档/取消归档命令；任务列表默认过滤归档项目，显式 project 可查。
- 调度器：归档项目到期计划被跳过并推进，不写 run；RunNow 拒绝；取消归档后恢复。
- `projectpref`：合并映射解析与归档 key 命中。

## 影响范围

- 后端：`store`（模型与读写）、`api`（项目接口/ctl/计划）、`schedule`（执行器）、
  共享项目偏好包、`cmd/lework`（ctl project list 标记与归档/取消归档命令）。
- 前端：共享 API 客户端增加 `archived` 字段与 `setProjectArchived`；Web 项目列表/详情页
  与手机端项目列表/详情页增加归档/取消归档入口、已归档分区与状态；侧栏归档项目沉底；
  计划表单禁用归档项目的新建与立即运行。旧客户端忽略新增字段与排序变化。
- 文档：本设计；实现后同步 `docs/product/current-limitations.md` 与 CHANGELOG 按习惯处理。
