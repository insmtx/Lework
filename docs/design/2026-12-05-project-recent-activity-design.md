# 项目列表「最近动态」设计

日期：2026-12-05
状态：已实现（v0.18.11）

## 背景与目标

项目列表页现在每张卡只有项目名、路径和在线状态，扫一眼看不出这个项目最近在做什么。
用户自用，不需要手写简介，也不希望为一句摘要调模型。目标是在项目卡上自动显示最近的
会话动态：

```
lework
~/go/src/lework
修复登录鉴权 · 12 个会话 · 2 小时前
```

具体要求：

- 手机端项目列表与网页项目页显示同一份数据。
- 不新增手动编辑入口，不新增数据库字段，不调用模型。
- 节点离线或取不到会话时，退回现有展示，不阻塞项目列表。

## 非目标

- 不生成「这个项目是干什么的」这种稳定介绍。
- 不把最近动态持久化到 `ProjectIndex`，离线节点不展示过期会话标题。
- 不改变项目排序（仍按现有活动时间规则）。
- 不感知客户端归档偏好：已归档会话仍计入会话数，也可能成为最近标题。

## 方案对比

### 方案一：客户端各自用已加载的会话拼

手机端 `AppShell` 已经加载全量会话，直接取 `groups` 里的最近会话即可，零后端改动。
网页项目页目前不加载会话，要额外为每台在线节点调用 `session.list`，两端逻辑重复。

### 方案二：控制面在 `/api/projects` 里补最近动态（采用）

控制面本来就为每台在线节点拉 `project.list`，再并行拉一次 `session.list`，按项目聚合出
「会话数 / 最近标题 / 最近时间」，随项目响应返回。两端只渲染，不各自维护聚合逻辑。

代价是每台在线节点多一次 `session.list`。手机端每个控制面事件都会触发项目刷新，因此
必须加短期缓存，否则会把节点调用放大。

### 方案三：agent 把动态塞进 `project.list`，或由模型生成摘要

前者要改 agent 协议与两端部署顺序；后者有模型成本与失效问题。都超出这个需求。

## 接口契约

`GET /api/projects` 的项目对象新增可选字段：

```json
{
  "key": "abc",
  "id": "abc",
  "canonical": "/w/repo",
  "vcs": "git",
  "nodes": [{ "node_id": "node_1", "online": true, "last_seen": "..." }],
  "last_seen": "2026-12-05T10:00:00Z",
  "activity": {
    "session_count": 12,
    "recent_title": "修复登录鉴权",
    "recent_at": "2026-12-05T08:00:00Z"
  }
}
```

- `activity` 只在至少有一台在线节点成功返回会话时出现。
- `session_count` 是该项目在可见在线节点上的顶层会话总数之和。
- `recent_title` 取最近一条有标题的会话；`recent_at` 是它的 `updatedAt`。
- 老客户端忽略新字段；新客户端在字段缺失时退回现有展示。

`ProjectSummary.activity` 在 `frontend/packages/api/src/types.ts` 中声明为可选对象。
`control-ui` 与移动端都从 `@lework/api` 复用该类型，不需要各写一份。

## 后端实现

改动集中在 `backend/internal/controlplane/api/projects.go` 与 `api.go`。

### 1. 响应结构

```go
type projectActivity struct {
	SessionCount int        `json:"session_count"`
	RecentTitle  string     `json:"recent_title,omitempty"`
	RecentAt     *time.Time `json:"recent_at,omitempty"`
}

type projectView struct {
	// ...现有字段
	Activity *projectActivity `json:"activity,omitempty"`
}

type sessionRecord struct {
	ID        string    `json:"id"`
	Directory string    `json:"directory,omitempty"`
	ProjectID string    `json:"projectID,omitempty"`
	Title     string    `json:"title,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}
```

agent 的 `session.list` 就是 `opencode.Session` 的 JSON，字段名是 `projectID` 与
`updatedAt`；控制面只需要这几个字段。

### 2. 拉取流程

保持现有「每台可见在线节点一个 goroutine」结构。在每个节点的 goroutine 内：

1. 先调用 `project.list`（现有逻辑不变）。
2. 成功且项目非空时，再调用 `session.list`，参数为空的 `directories`（列出该节点全部
   会话）。失败只影响动态，不影响项目本身。
3. 把会话按项目聚合成本节点的 `map[projectKey]projectActivity`。

`session.list` 用独立的上限：

```go
const (
	projectActivityTTL     = 15 * time.Second
	projectActivityTimeout = 5 * time.Second
)
```

调用前在请求 context 上再包一层 `context.WithTimeout(ctx, projectActivityTimeout)`，
避免默认 30 秒的 `requestTimeout` 被一次慢会话列表拖住整个项目页。

### 3. 会话归属项目

对每个会话说：

- `ProjectID` 非空且不是 `"global"`：在该节点本次的 `project.list` 结果里找同 ID 的
  项目，用 `projectkey.Key(id, canonical)` 作为键；找不到就跳过。
- `ProjectID` 为空或是 `"global"`：按目录匹配。取 `canonical` 是会话目录前缀且最长的
  项目，键用 `projectkey.Key("global", canonical)`。这样兼容无提交仓库，也兼容不上报
  `projectID` 的 dsh 会话。

前缀判断按路径分段，不能直接用字符串前缀：

```go
// canonicalContains 判断 dir 是否在 root 之内；按 / 分段，避免 /w/repo 匹配 /w/repository。
func canonicalContains(root, dir string) bool {
	root = strings.TrimRight(root, "/")
	dir = strings.TrimRight(dir, "/")
	if root == "" || dir == "" {
		return false
	}
	return dir == root || strings.HasPrefix(dir, root+"/")
}
```

聚合规则：

- 每条匹配的会话 `SessionCount++`。
- 记录 `UpdatedAt` 最新的、标题非空的会话作为 `RecentTitle` / `RecentAt`；标题为空的
  新会话不会把已有标题顶掉。

### 4. 多节点合并

实时结果里，每个节点的动态按项目键累加：

- `SessionCount` 相加。
- `RecentAt` 取最晚；对应的 `RecentTitle` 胜出。

索引兜底（离线节点）不产生动态。离线节点所在的项目可以因为另一台在线节点而有动态，
这正是想要的效果。

### 5. 缓存

在 `API` 上增加一个小缓存，避免手机端事件刷新把 `session.list` 打成高频调用：

```go
type activityEntry struct {
	expires time.Time
	byKey   map[string]projectActivity
}

type activityCache struct {
	mu      sync.Mutex
	entries map[string]activityEntry
	flight  singleflight.Group
}
```

- 缓存键是 `nodeID`，值是该节点各项目的动态，TTL 15 秒。
- 命中直接返回；未命中用 `singleflight` 合并同一节点的并发请求。
- 成功（包括空列表）写入缓存；失败按空结果返回并同样缓存，避免节点不支持
  `session.list` 时每 300ms 重试一次。下次 TTL 到期再试。
- 缓存只存在进程内存。多实例部署各自缓存，不做跨实例共享；这是展示提示，不需要
  强一致。
- 节点数量有限，缓存条目不做主动淘汰。

`New` 里初始化 `activityCache`，测试装配因此自动带上。

### 6. 失败与兼容

- `session.list` 超时、报错、返回坏 JSON：该节点动态为空，`/api/projects` 仍返回 200。
- 老 agent 没有 `session.list`：复用 `supportsMethod` 判断；能力列表为空时仍尝试调用，
  失败后按上面的空结果处理。
- 老控制面不返回 `activity`：新客户端按无动态渲染。

## 前端实现

### 手机端

`frontend/apps/mobile/app/projects.tsx` 的 `ProjectCard` 增加一行，放在路径和状态之间：

```tsx
const activity = project.activity;
const summary = [
	activity?.recent_title?.trim(),
	activity ? `${activity.session_count} 个会话` : "",
	formatRelativeTime(activity?.recent_at),
]
	.filter(Boolean)
	.join(" · ");
```

有 `summary` 时用 `styles.recent`（次要文字、最多两行）显示；没有时整行省略，保留现有
「节点离线 / 暂无会话」。

### 网页端

`frontend/packages/control-ui/src/console-app/control-plane/workspaces-view.tsx` 在路径
`code` 下方加同一行，复用 `formatRelativeTime`（`../../sidebar/model`）。没有动态时不占位。

### 时间格式

两端已有 `formatRelativeTime`，`recent_at` 是 ISO 字符串，直接传入即可；空值返回空串，
由上面对 `summary` 的过滤处理。

## 测试

后端（`backend/internal/controlplane/api/projects_test.go`）：

1. 单节点：项目 + 两条会话，断言 `activity.session_count`、最近标题与时间。
2. `global` 项目：两个无提交仓库目录，会话目录分别落在两个项目下，断言不串项目。
3. dsh 场景：会话没有 `projectID`，只靠目录匹配，断言仍然归到正确项目。
4. 多节点：同一项目在两台在线节点上各有会话，断言数量相加、标题取更晚的一条。
5. 缓存：同一节点连续两次请求，第二次不再向 agent 发 `session.list`；把缓存 TTL
   调小后再次请求会重新拉取。
6. 降级：`session.list` 返回错误时响应仍为 200，项目数据完整、`activity` 缺失。
7. 现有项目列表用例改为同时回复 `project.list` 与 `session.list`（新增测试辅助函数），
   避免每个用例等满请求超时。

前端：

- `pnpm -r typecheck` 覆盖新字段。
- 项目列表渲染用现有手动验证；格式化本身是纯展示逻辑，不新增单测。

## 风险与限制

- 最近动态最多滞后一个 TTL（15 秒）；手动下拉刷新也可能拿到缓存值。
- 会话数包含客户端已归档的会话，因为归档是账号偏好，控制面聚合不感知。
- 每次项目列表刷新最多为每台在线节点增加一次 `session.list`，15 秒一次；节点很多时
  仍有成本，后续可改为 agent 心跳上报或在控制面做更长的缓存。
- 无提交仓库在不同机器上的 `canonical` 不同时，项目本来就不会聚合，动态也各自独立。

## 涉及文件

- `backend/internal/controlplane/api/projects.go`：响应字段、会话聚合、缓存。
- `backend/internal/controlplane/api/api.go`：`API` 增加并初始化缓存。
- `backend/internal/controlplane/api/projects_test.go`：新用例与现有用例适配。
- `frontend/packages/api/src/types.ts`：`ProjectSummary.activity`。
- `frontend/apps/mobile/app/projects.tsx`：项目卡动态行。
- `frontend/packages/control-ui/src/console-app/control-plane/workspaces-view.tsx`：网页
  项目卡动态行。

## 实施顺序

1. 后端响应结构与 `session.list` 拉取/聚合。
2. 缓存与降级。
3. 后端测试（含现有用例适配）。
4. 前端类型与两端渲染。
5. `gofmt -s`、`go vet ./...`、`go test -p 1 ./...`、前端 typecheck。
