# 会话模型选择（OpenCode / DSH / Codex）设计

日期：2026-12-05
状态：已实现

## 1. 意图与原因

目前三个客户端的输入框都能选「项目 + 引擎」，但无法选模型。用户要在新建会话时指定模型，并在已有会话里随时切换，行为接近 OpenCode 的 `/model`，但入口是输入框旁边的 chip，而不是斜杠命令。

模型列表必须来自节点上各引擎**当前已配置**的模型，不能在前端硬编码；选择要在会话内被引擎记住，刷新/重进会话仍能显示当前模型。

## 2. 目标

- 移动端与网页控制面都能在新建会话时选 `provider/model`。
- 已有会话能切换模型，并显示当前模型。
- 三个引擎全部支持：OpenCode、DSH、Codex。
- 模型列表按 provider 分组；读不到/为空时给出明确提示。
- 未手选模型时不传模型，交给引擎默认（OpenCode 配置默认 / DSH `catalog.default` / Codex `isDefault`）。

## 3. 非目标

- 不做 variant / reasoningEffort（OpenCode 的 `#high`、DSH 的 `reasoningEffort`、Codex 的 `effort`）。第一版只切 `provider/model`。
- 不做「记住上次选择」的跨会话偏好；新会话默认回引擎默认。
- 不改造现有「节点模型配置」页（`model.snapshot` / `provider.save`），它负责配置 provider，不负责会话选择。
- 不为 Codex 造「立即切换线程模型」的假接口：切换从下一轮生效。

## 4. 约束与已确认事实

- OpenCode `GET /api/model` 会返回 `settings.apiKey`。现有 `opencode.Client.ListModels` 已只投影 `id/modelID/providerID/name`，**必须复用它**，不得把原始响应往上传。
- OpenCode 切换：`POST /api/session/{id}/model`，body `{"model":{"providerID","id"}}`；会话对象带 `model`。
- DSH：`session/modelCatalog`（无请求参数）返回 `ModelCatalog{default, groups[], failures[]}`；`session/selectModel` 入参 `{sessionId, provider, model}`，返回 `{selected}`；当前模型在 `session/list` 的 `projections.values.modelSelection.next ?? lastUsed`。
- Codex：`model/list` 返回 `{data:[{id,model,displayName,isDefault,hidden,...}], nextCursor}`；`turn/start` 接受 `model`；`thread` 带 `model/modelProvider`。没有独立的立即切换 RPC。
- 节点无入站端口，所有模型调用仍走控制面 → agent `callAgent`。
- `internal/**` 不得 `panic`；错误用 `%w` 包装。前端是移动优先。

## 5. 方案选择

### A. 可选能力接口（`ModelLister` / `ModelSelector`）
照 `CommandRunner` 模式，只有实现的引擎才可切换，handler 用类型断言。
- 优点：不动 `SessionBackend`；缺能力时返回 `ErrEngineUnsupported`。
- 缺点：模型是三个引擎都支持的一等功能，做成可选会让新引擎静默缺失，直到运行时报错。

### B. 加进 `SessionBackend`（采纳）
`SessionBackend` 增加 `ListSessionModels` / `SelectSessionModel` 两个必选方法。
- 优点：编译器保证每个现有和未来引擎都实现；handler 无类型断言；模型选择是产品承诺，不是可选装饰。
- 代价：三个真实后端各加两个方法；测试桩因为嵌入接口，不受影响。
- 名字刻意不叫 `ListModels`，避免与 `opencode.Client` 现有的节点级 `ListModels` 冲突。

采纳 B。若未来出现确实无法列模型的引擎，再拆成可选接口，而不是现在为假想情况加一层。

## 6. 跨引擎数据形状

共享类型放在 `backend/internal/agentd/opencode/types.go`（现有跨引擎会话类型的落点）：

```go
// ModelRef 是会话当前模型；Codex 没有 provider，ProviderID 为空。
type ModelRef struct {
    ProviderID string `json:"providerID,omitempty"`
    ID         string `json:"id"`
}

// ModelOption 是可选项。Name 为展示名；没有时前端回退 ID。
type ModelOption struct {
    ProviderID string `json:"providerID,omitempty"`
    ID         string `json:"id"`
    Name       string `json:"name"`
}

// ModelCatalog 是某引擎在某目录下可选的模型；Default 可能为空。
type ModelCatalog struct {
    Models  []ModelOption `json:"models"`
    Default *ModelRef     `json:"default,omitempty"`
}
```

`opencode.Session` 增加 `Model *ModelRef`（`json:"model,omitempty"`）。

各引擎映射：

| 引擎 | 列表来源 | `ProviderID` | `ID` | 默认 |
|---|---|---|---|---|
| OpenCode | `Client.ListModels(dir)` + `DefaultModel(dir)` | `providerID` | **`id`** | `DefaultModel.id` |
| DSH | `session/modelCatalog` | `groups[].id` | `groups[].models[].id` | `catalog.default.provider/model` |
| Codex | `model/list`（`data[]`，跳过 `hidden`） | 空 | `model` | `isDefault` |

空列表返回 `models: []`，不能是 `null`。

**OpenCode 的 `id` 不是 `modelID`，也不是 `provider/model` 复合串。** 本机 opencode v2.4.3 实测：目录 `/tmp/opencode` 下 16 个模型全部 `id == modelID`（如 `deepseek-flash`）；`POST /api/session/{id}/model` 对 `id:"deepseek-flash"` 生效，对 `id:"yygullm/deepseek-flash"` 同样返回 204 但不校验、会把会话模型写成不存在的复合串。因此必须原样使用目录条目里的 `Model.ID`；`Model.ModelID` 只用于发给 Provider 的真实模型名，不用于会话选择。现有 `opencode/model_test.go` 里 `id:"p/m"` 的夹具与 v2.4.3 不一致，新代码不要照抄；也不在本任务里改节点模型配置页。

DSH 的字段取自本机安装包：`default{provider, model}`、`groups[]{id, name, models[]{id, name, description?, reasoning?}}`、`failures[]{id, name, message}`。`ModelOption.Name` 用 `models[].name || models[].id`。

当前模型投影：

- OpenCode：`sessionWire.Model` → `Session.Model`。
- DSH：`sessionItemWire.Projections.Values.ModelSelection` → `SessionListItem.Model` → `Session.Model`，取 `next`，为空取 `lastUsed`。
- Codex：`Thread.Model` / `Thread.ModelProvider` → `Session.Model`。

## 7. 节点 agent

### 7.1 接口（`backend/internal/agentd/engine/engine.go`）

```go
type SessionBackend interface {
    // ...现有方法
    ListSessionModels(ctx context.Context, directory string) (opencode.ModelCatalog, error)
    SelectSessionModel(ctx context.Context, sessionID, providerID, modelID string) error
}
```

### 7.2 RPC

在 `backend/internal/agentd/handler/handler.go` 增加：

- `model.list`，参数 `{engine, directory}`：
  1. `engine` 必填且必须是已注册引擎；
  2. `directory` 必填、绝对路径，走 `confineDirectory`；
  3. 非 OpenCode 引擎先检查 `engineRunning`，未启动返回 `ErrEngineNotRunning`；
  4. 调 `ListSessionModels`，直接返回 `opencode.ModelCatalog`。
- `session.model`，参数 `{session_id, provider_id, model_id}`：
  1. `session_id`、`model_id` 必填；
  2. 用现有 `sessionEngineName` 找引擎，调 `SelectSessionModel`；
  3. 返回 `opencode.ModelRef{ProviderID, ID}`。

`session.create` 增加可选 `model`（`*opencode.ModelRef`）：创建成功后若带 model，立即 `SelectSessionModel`。选择失败则返回错误（空会话会留在列表，用户可重试或删除）；这是可接受的边界代价，不额外引入「创建回滚」状态机。

能力清单：`runner.Capabilities()` 增加 `"model.list"`、`"session.model"`。旧节点没有这两项，控制面按能力隐藏入口。

### 7.3 OpenCode

- `ListSessionModels`：调用现有 `ListModels(directory)` 和 `DefaultModel(directory)`，映射成 `opencode.ModelCatalog`。
- `SelectSessionModel`：`POST /api/session/{id}/model`，body `{"model":{"providerID":p,"id":m}}`；`modelID` 为空直接返回参数错误。

### 7.4 DSH

- `dsh.Client` 增加：
  - `ModelCatalog(ctx)`：调 `session/modelCatalog`（无参），解析 `default/groups/failures`；
  - `SelectModel(ctx, sessionID, provider, model)`：调 `session/selectModel`。
- `dsh.Backend.ListSessionModels`：映射 groups；`default` 映射到 `ModelRef`。`groups` 为空且 `failures` 非空时返回聚合错误，否则忽略部分 provider 失败。
- `dsh.Backend.SelectSessionModel`：`modelID` 不能为空，provider 原样传。
- `sessionItemWire` 的 `projections.values` 增加 `modelSelection`，`SessionItemToSession` 填充 `Session.Model`。

### 7.5 Codex

- `codex/types.go`：`Thread` 增加 `Model string`、`ModelProvider string`；`TurnStartParams` 增加 `Model string \`json:"model,omitempty"\``。
- `codex.Backend` 增加 `selectedModels map[string]string`（threadID → model），在构造时初始化。
- `ListSessionModels`：调 `model/list`，映射 `displayName`、`model`、`isDefault`。分页字段存在，但先取第一页；模型数量小，不做游标循环。跳过 `hidden: true`（服务端默认也可能已过滤，前端不再二次判断）。
- `SelectSessionModel`：**不立即发 RPC**，写入 `selectedModels`。`Prompt` 组装 `TurnStartParams` 时带上该 model。
- `toSession` 填充 `Session.Model`：**Codex 的 `ProviderID` 固定为空**，`ID = thread.Model`；这样与 `ModelOption.ProviderID` 为空的数据同构，选择器按 `id` 匹配即可高亮当前项。
- 为了让「刷新后仍显示当前模型」在 Codex 上也成立：`ListSessions` 和 `CreateSession` 返回前用 `selectedModels` 覆盖 `Session.Model`（尚未生效的选择也显示出来）；`Prompt` 成功后保留该映射，下一轮线程自身会更新 `thread.Model`。
- 已知限制：agent 重启后内存里的未生效选择丢失，下一轮回线程默认。

## 8. 控制面 API

在 `backend/internal/controlplane/api/` 增加：

- `GET /api/nodes/{id}/models?engine=<opencode|dsh|codex>&directory=<abs>`：
  - `nodeRoute`；校验 engine、directory 绝对；
  - `supportsMethod(view, "model.list")`，否则 409 `capability_unavailable`；
  - 转发 `model.list`，原样返回 `{models, default}`。
- `POST /api/sessions/{nodeID}/{sessionID}/model`，body `{provider_id, model_id}`：
  - `nodeRoute`；`supportsMethod(view, "session.model")`；
  - 转发 `session.model`，返回 `{providerID, id}`。
- `POST /api/sessions` 的 body 增加可选 `model: {provider_id, model_id}`，透传到 `session.create`。若带 `model` 而节点不支持 `session.model`，返回 409 `capability_unavailable`，不能静默丢掉用户选择（旧的 JSON 解码会忽略未知字段）。

参数结构放在 `api/sessions.go` 现有参数块附近，字段名与 agentd 协议一一对应。

## 9. `@lework/api`

`frontend/packages/api/src/types.ts` 增加并导出：

```ts
export interface ModelRef { providerID?: string; id: string }
export interface ModelOption { providerID?: string; id: string; name: string }
export interface ModelCatalog { models: ModelOption[]; default?: ModelRef | null }
```

`Session` 增加 `model?: ModelRef | null`。

`client.ts`：

```ts
listNodeModels(node: string, engine: Engine, directory: string): Promise<ModelCatalog>;
selectSessionModel(node: string, session: string, model: ModelRef): Promise<ModelRef>;
createSession(node, directory, engine?, model?: ModelRef | null): Promise<Session>;
```

`createSession` 未传 model 时不写 `model` 字段（保持旧请求形状）。

## 10. 前端行为

### 10.1 共用规则

- 只有节点能力包含 `model.list` 时才渲染模型 chip；旧节点不显示。
- 新建会话：model 初始为 `null`（= 引擎默认）；切换引擎时重置为 `null`。
- chip 文案：已选则用 `ModelOption.name || id`；未选手写「默认」。
- 打开选择器时才拉 `listNodeModels`；拉取中显示 loading；失败显示错误文案；空列表显示「该引擎没有可用模型」。发送始终不被模型读取阻断。
- 列表按 `providerID` 分组，空 provider 归到「默认」；组内当前项高亮，`catalog.default` 标「默认」。当前项匹配规则：`ModelOption.ProviderID` 为空时只比 `id`（Codex），否则比 `providerID + id`。
- 已有会话切换成功后立即更新本地显示；Codex 的选择器脚注「下一轮生效」。

### 10.2 移动端

- `frontend/apps/mobile/src/ui/option-sheet.tsx`：`OptionSheetItem` 增加可选 `group`，列表在 group 变化时渲染分组标题。这是唯一需要的通用弹层改动。
- 首页 `app/index.tsx` **不走 `GlobalComposer`**，而是 `ComposerBar` + `ComposerChip`（`src/ui/composer-bar.tsx`）。在项目、引擎 chip 旁直接加一个 `ComposerChip`；`ComposerChip` 本身已是通用组件，不需要改。
- `frontend/apps/mobile/src/ui/global-composer.tsx`：新增 `modelLabel?`、`onPickModel?`，在 engine chip 旁渲染；项目页与会话页共用（这两页用的就是 `GlobalComposer`）。
- `app/index.tsx`、`app/projects/[key].tsx`：增加 `model` state、`modelSheetOpen`、目录/引擎变化时清空；`sendToProject` 传入 model。
- `app/session/[node]/[id].tsx`：从 `current.model` 初始化显示；打开选择器拉目录 catalog；成功后更新本地 override 并显示。
- `src/composer/send.ts`：`sendToProject` 增加 `model?: ModelRef`，放在参数末尾，透传 `createSession`。

### 10.3 网页

- `frontend/packages/control-ui/src/components/composer.tsx`（或其页面容器）旁新增模型 chip；数据与选中项由页面传入。
- `new-task-view.tsx`、`project-view.tsx`：与移动端相同的 state 规则，发送时传 model。
- `session-panel.tsx`：引擎徽标旁显示模型 chip；打开时拉 catalog；切换调 `selectSessionModel`，成功后更新本地 override。
- 新建两个页面共用的小组件（`ModelPicker` 或按钮 + 下拉）放在 `control-ui/src/components/`，不复制三份。

## 11. 边界与错误

- 引擎未运行：`model.list` 返回 `ErrEngineNotRunning`；前端在选择器里显示「引擎未启动」，发送仍可用默认。
- 目录不属于节点工作区：`confineDirectory` 复用现有错误。
- OpenCode 默认模型接口返回 `null`：`default` 省略，UI 只显示「默认」不标具体项。本机 v2.4.3 即使在配置里写了 `model`，该接口也可能返回 `null`，因此不能依赖它来决定默认模型；未手选时直接不传 model。
- DSH provider 部分失败：有可用 groups 时忽略 failures；全失败时返回聚合错误。
- Codex `model/list` 为空：空列表提示，不阻断发送。

## 12. 测试

后端：

- handler：`model.list` 参数校验/能力、引擎未启动、`session.model` 路由到正确引擎、`session.create` 带 model 时调用选择。
- opencode：`ListSessionModels` 复用安全投影且不含 `apiKey`；`SelectSessionModel` 请求体形状。
- dsh：catalog 映射（groups/default/failures）、selectModel 请求、session/list 的 `modelSelection` 投影。
- codex：`model/list` 映射、选择后下一次 `turn/start` 带 model、thread 的 model 投影。
- controlplane api：路由能力门禁、参数透传、`createSession` 带 model。

前端：

- `pnpm -r typecheck`、`pnpm -r test`。
- 若抽出纯分组函数（providerID → 分组），补一个断言测试。

提交前按 AGENTS.md：`gofmt -s -w .`、`go vet ./...`、`go build ./...`、`go test -p 1 ./...`，前端按仓库命令跑 typecheck/test/build。

## 13. 兼容性与迁移

- 无数据库变更。
- 旧节点没有 `model.list` / `session.model` 能力：控制面 409，前端隐藏 chip，其他功能不变。
- 旧会话没有 `model` 字段：显示「默认」，首次切换后写入。
- 不改现有 `model.snapshot` / 节点模型配置接口。

## 14. 留给实现者

- DSH 无参 RPC 的具体信封（`args:null` 还是空对象）以本机 `dsh` 或现有 typert 行为为准；实现时用一个 httptest 固定请求体并在真实 dsh 上手工验一次。typert 声明里 `session/modelCatalog` 的 `parameters` 为空数组。
- Codex `model/list` 的条目是 `Model`，`model` 是必填的稳定模型值，`id` 也必填；`turn/start.model` 用 `model`。本机没有 codex 二进制，协议形状来自官方 schema，实现时若条件允许用真实 codex 验一次。
- 网页模型选择器的具体视觉（按钮组 vs 下拉）交给实现者；行为与状态规则已定。
- 移动端分组标题的视觉样式复用现有 `OptionSheet` 风格。
