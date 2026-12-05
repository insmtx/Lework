# 会话模型选择实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在移动端与网页控制面的会话输入框里，为 OpenCode、DSH、Codex 增加按 provider 分组的模型选择，新建会话可指定，已有会话可切换并显示当前模型。

**Architecture:** 模型是三个引擎的一等会话能力，直接加进 `engine.SessionBackend`；节点 agent 新增 `model.list` / `session.model` 两个 RPC，控制面代理为浏览器/移动端路由，`@lework/api` 暴露方法，两个前端共用同一套状态规则。列表实时读引擎，不在前端硬编码；未手选时不传模型，交给引擎默认。

**Tech Stack:** Go 1.25、`net/http`、GORM（本任务无变更）、Next.js/React、Expo/React Native、pnpm workspace、Vitest。

**Spec:** `docs/design/2026-12-05-model-selection-design.md`

## Global Constraints

- Go 代码不 `panic`；错误用 `fmt.Errorf("...: %w", err)`；单行 <120 字符；Tab 缩进。
- 模型列表是实时数据，禁止在前端硬编码任何模型名。
- 任何层都不得把 OpenCode 的 `settings.apiKey` 往上传；只用 `opencode.Client.ListModels` 已投影的安全字段。
- OpenCode 的模型 id 必须用目录条目的 `Model.ID`（本机 v2.4.3 为 provider 内 id，如 `deepseek-flash`），不得用 `Model.ModelID`，也不得拼 `provider/model`。
- 旧节点（没有 `model.list` / `session.model` 能力）必须隐藏入口；带 model 的 `POST /api/sessions` 必须 409，不能静默丢选择。
- 移动端是一等公民；所有新交互先保证手机可用。
- 提交前：`gofmt -s -w .`、`go vet ./...`、`go build ./...`、`go test -p 1 ./...`；前端 `pnpm -r typecheck && pnpm -r test` 和 `pnpm --filter @lework/control-plane build`。

## Review Focus

- OpenCode 选择请求带的是目录条目的 `id`（provider 内 id），不是复合串；错误 id 也会 204，必须靠测试钉住请求体。
- Codex 已选但尚未在下一轮生效的模型，刷新会话列表后仍要显示；靠 `selectedModels` 覆盖 `Session.Model`。
- 旧节点收到带 model 的新建请求时不能“成功但丢掉模型”；控制面必须 409。
- DSH `session/modelCatalog` 的无参信封与部分 provider 失败：不能因为一个 provider 失败就清空整个列表。
- 模型读取失败不能阻断发送；空列表与读取失败要在选择器里区分。

---

### Task 1: 共享模型类型与 OpenCode 会话当前模型

**Files:**
- Modify: `backend/internal/agentd/opencode/types.go`
- Test: Create `backend/internal/agentd/opencode/types_test.go`

**Interfaces:**
- Consumes: 现有 `Session.UnmarshalJSON`、`sessionWire`。
- Produces:
  - `type ModelRef struct { ProviderID string \`json:"providerID,omitempty"\`; ID string \`json:"id"\` }`
  - `type ModelOption struct { ProviderID string \`json:"providerID,omitempty"\`; ID string \`json:"id"\`; Name string \`json:"name"\` }`
  - `type ModelCatalog struct { Models []ModelOption \`json:"models"\`; Default *ModelRef \`json:"default,omitempty"\` }`
  - `Session.Model *ModelRef`（JSON `model,omitempty`）

- [ ] **Step 1: Write the failing test**

```go
func TestSessionUnmarshalProjectsModel(t *testing.T) {
	raw := []byte(`{"id":"ses_1","model":{"providerID":"yygullm","id":"deepseek-flash"},
		"location":{"directory":"/w"},"time":{}}`)
	var got Session
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.Model == nil || got.Model.ProviderID != "yygullm" || got.Model.ID != "deepseek-flash" {
		t.Fatalf("Model = %+v", got.Model)
	}
}

func TestSessionUnmarshalWithoutModelLeavesNil(t *testing.T) {
	var got Session
	if err := json.Unmarshal([]byte(`{"id":"ses_1","location":{},"time":{}}`), &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.Model != nil {
		t.Fatalf("Model = %+v, want nil", got.Model)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./backend/internal/agentd/opencode -run 'TestSessionUnmarshal' -count=1`
Expected: FAIL，`Session` 没有 `Model` 字段。

- [ ] **Step 3: Implement types and projection**

在 `types.go` 增加三个类型，并给 `Session` 加 `Model *ModelRef`。在 `sessionWire` 增加 `Model *ModelRef \`json:"model"\``，`UnmarshalJSON` 里写 `s.Model = wire.Model`。

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./backend/internal/agentd/opencode -run 'TestSessionUnmarshal' -count=1`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add backend/internal/agentd/opencode/types.go backend/internal/agentd/opencode/types_test.go
git commit -m "feat(agentd): 增加跨引擎模型类型与 OpenCode 会话模型投影"
```

---

### Task 2: OpenCode 模型目录与切换

**Files:**
- Modify: `backend/internal/agentd/opencode/model.go`
- Test: `backend/internal/agentd/opencode/model_test.go`

**Interfaces:**
- Consumes: `Client.ListModels(ctx, directory)`、`Client.DefaultModel(ctx, directory)`、`Client.doJSON`。
- Produces:
  - `func (c *Client) ListSessionModels(ctx context.Context, directory string) (ModelCatalog, error)`
  - `func (c *Client) SelectSessionModel(ctx context.Context, sessionID, providerID, modelID string) error`

- [ ] **Step 1: Write the failing tests**

```go
func TestListSessionModelsMapsCatalogAndDefault(t *testing.T) {
	// 两个请求：先 /api/model，再 /api/model/default。用 httptest 按路径分流。
	// models 返回 [{"id":"deepseek-flash","modelID":"deepseek-flash","providerID":"yygullm","name":"DeepSeek Flash"}]
	// default 返回 {"data":{"id":"deepseek-flash","modelID":"deepseek-flash","providerID":"yygullm","name":"DeepSeek Flash"}}
	// 断言 catalog.Models[0].ID == "deepseek-flash"（不是 "yygullm/deepseek-flash"）
	// 断言 catalog.Default.ProviderID == "yygullm" && catalog.Default.ID == "deepseek-flash"
}

func TestSelectSessionModelPostsProviderAndLocalID(t *testing.T) {
	// sever 断言 method == POST、path == "/api/session/ses_1/model"
	// body JSON == {"model":{"providerID":"yygullm","id":"deepseek-flash"}}
	// 返回 204
}

func TestSelectSessionModelRejectsEmptyID(t *testing.T) {
	// 调 SelectSessionModel(ctx,"ses_1","yygullm","")，断言 err != nil，且没有发请求
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./backend/internal/agentd/opencode -run 'TestListSessionModels|TestSelectSessionModel' -count=1`
Expected: FAIL，方法不存在。

- [ ] **Step 3: Implement**

`ListSessionModels` 复用 `ListModels` + `DefaultModel`，把 `opencode.Model` 映射成 `ModelOption{ProviderID: m.ProviderID, ID: m.ID, Name: m.Name}`；`Default` 用 `ModelRef{ProviderID: def.ProviderID, ID: def.ID}`。空列表初始化为 `make([]ModelOption, 0, len(models))`。

`SelectSessionModel` 在 `modelID == ""` 时返回参数错误；否则：

```go
body := struct {
	Model ModelRef `json:"model"`
}{Model: ModelRef{ProviderID: providerID, ID: modelID}}
return c.doJSON(ctx, http.MethodPost, "/api/session/"+url.PathEscape(sessionID)+"/model", body, nil)
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./backend/internal/agentd/opencode -run 'TestListSessionModels|TestSelectSessionModel' -count=1`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add backend/internal/agentd/opencode/model.go backend/internal/agentd/opencode/model_test.go
git commit -m "feat(agentd): OpenCode 支持模型目录与切换"
```

---

### Task 3: DSH 模型目录、切换与当前模型投影

**Files:**
- Modify: `backend/internal/agentd/dsh/methods.go`
- Modify: `backend/internal/agentd/dsh/adapter.go`
- Modify: `backend/internal/agentd/dsh/backend.go`
- Test: `backend/internal/agentd/dsh/methods_test.go`、`backend/internal/agentd/dsh/adapter_test.go`

**Interfaces:**
- Consumes: `Client.Call`、`Client.CallArgs`、`session/list` 现有解码。
- Produces:
  - `type ModelCatalog struct { Default ModelSelection; Groups []ModelCatalogGroup; Failures []ModelCatalogFailure }`
  - `func (c *Client) ModelCatalog(ctx context.Context) (ModelCatalog, error)`
  - `func (c *Client) SelectModel(ctx context.Context, sessionID, provider, model string) error`
  - `func (b *Backend) ListSessionModels(ctx context.Context, directory string) (opencode.ModelCatalog, error)`
  - `func (b *Backend) SelectSessionModel(ctx context.Context, sessionID, providerID, modelID string) error`
  - `SessionListItem.Model *opencode.ModelRef`

DSH wire 形状（来自本机安装包的 typert 声明）：`default{provider,model}`、`groups[]{id,name,models[]{id,name}}`、`failures[]{id,name,message}`。

- [ ] **Step 1: Write the failing tests**

```go
func TestSessionListProjectsModelSelection(t *testing.T) {
	// session/list 返回 items[0].projections.values.modelSelection =
	//   {"lastUsed":{"provider":"a","model":"old"},"next":{"provider":"b","model":"new"}}
	// 断言 ListSessionItems()[0].Model == &opencode.ModelRef{ProviderID:"b", ID:"new"}
}

func TestSessionListFallsBackToLastUsed(t *testing.T) {
	// next 为 null、lastUsed 为 {"provider":"a","model":"m"}
	// 断言 Model.ID == "m"
}

func TestModelCatalogMapsGroupsAndDefault(t *testing.T) {
	// httptest 断言 method "session/modelCatalog"，payload.args == {}
	// 返回 groups=[{id:"p",name:"P",models:[{id:"m",name:"M"}]}], default={provider:"p",model:"m"}
	// 断言 catalog.Default.ProviderID=="p"、Models[0].ID=="m"、Models[0].Name=="M"
}

func TestModelCatalogAllProvidersFailedReturnsError(t *testing.T) {
	// groups=[]、failures=[{id:"p",message:"boom"}]
	// 断言 error 包含 "boom"
}

func TestSelectModelSendsSessionProviderModel(t *testing.T) {
	// 断言 method "session/selectModel"，body 的 request 为
	//   {"sessionId":"session-1","provider":"p","model":"m"}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./backend/internal/agentd/dsh -run 'TestSessionList|TestModelCatalog|TestSelectModel' -count=1`
Expected: FAIL。

- [ ] **Step 3: Implement**

- `methods.go`：给 `sessionItemWire.Projections.Values` 增加：

```go
ModelSelection struct {
	Next     *struct{ Provider, Model string } `json:"next"`
	LastUsed *struct{ Provider, Model string } `json:"lastUsed"`
} `json:"modelSelection"`
```

`item()` 取 `next`，为空取 `lastUsed`，写入 `SessionListItem.Model`。
- `adapter.go`：`SessionItemToSession` 带上 `Model: item.Model`。
- `methods.go` 增加 DSH 本地 catalog 类型与 `ModelCatalog`：用 `c.CallArgs(ctx, "session/modelCatalog", struct{}{})`（typert 声明无参数，发送 `args:{}`）；解码后若 `len(Groups)==0 && len(Failures)>0`，返回包含失败 message 的错误。
- `methods.go` 增加 `SelectModel`：`c.Call(ctx, "session/selectModel", struct{ SessionID, Provider, Model string }{...})`（`Call` 会包成 `request`，与 typert 的参数名一致）。
- `backend.go` 增加 `ListSessionModels`（映射 groups/default，空列表用 `make([]opencode.ModelOption,0,...)`）与 `SelectSessionModel`（`modelID == ""` 报错，provider 原样传）。

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./backend/internal/agentd/dsh -run 'TestSessionList|TestModelCatalog|TestSelectModel' -count=1`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add backend/internal/agentd/dsh
git commit -m "feat(agentd): DSH 支持模型目录、切换与当前模型投影"
```

---

### Task 4: Codex 模型目录、待生效选择与当前模型投影

**Files:**
- Modify: `backend/internal/agentd/codex/types.go`
- Modify: `backend/internal/agentd/codex/backend.go`
- Modify: `backend/internal/agentd/codex/adapter.go`
- Test: `backend/internal/agentd/codex/backend_test.go`、`backend/internal/agentd/codex/adapter_test.go`

**Interfaces:**
- Consumes: `Client.Call`、`thread/list`、`thread/start`、`turn/start`。
- Produces:
  - `Thread.Model string`、`Thread.ModelProvider string`
  - `TurnStartParams.Model string \`json:"model,omitempty"\``
  - `type ModelListResponse struct { Data []Model \`json:"data"\`; NextCursor *string \`json:"nextCursor"\` }`
  - `type Model struct { ID, Model, DisplayName string; IsDefault, Hidden bool }`
  - `func (b *Backend) ListSessionModels(ctx context.Context, directory string) (opencode.ModelCatalog, error)`
  - `func (b *Backend) SelectSessionModel(ctx context.Context, sessionID, providerID, modelID string) error`
  - `Backend.selectedModels map[string]string`

- [ ] **Step 1: Write the failing tests**

```go
func TestListSessionModelsMapsDefaultAndSkipsHidden(t *testing.T) {
	// model/list 返回 data=[{id:"x",model:"gpt-x",displayName:"GPT X",isDefault:true},
	//                          {id:"h",model:"hidden",displayName:"H",hidden:true}]
	// 断言 Models 只有 1 项：ID=="gpt-x"、Name=="GPT X"、Default.ID=="gpt-x"
}

func TestSelectSessionModelMakesNextTurnUseModel(t *testing.T) {
	// 先 SelectSessionModel(ctx,"th-1","","gpt-x")
	// 再 Prompt(ctx,"th-1","hi")，断言 turn/start body 的 model == "gpt-x"
}

func TestListSessionsShowsPendingCodexModel(t *testing.T) {
	// thread/list 返回 thread model=""，先 SelectSessionModel(...,"gpt-x")
	// 断言 ListSessions 返回的 Session.Model.ID == "gpt-x"
}

func TestThreadModelProjectsCurrentModel(t *testing.T) {
	// thread/list 返回 model="gpt-y"、modelProvider="openai"
	// 断言 Session.Model == &opencode.ModelRef{ProviderID:"", ID:"gpt-y"}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./backend/internal/agentd/codex -run 'TestListSessionModels|TestSelectSessionModel|TestListSessionsShowsPending|TestThreadModelProjects' -count=1`
Expected: FAIL。

- [ ] **Step 3: Implement**

- `types.go`：加字段与 `ModelListResponse`/`Model`；`TurnStartParams` 加 `Model string \`json:"model,omitempty"\``。
- `backend.go`：`Backend` 加 `selectedModels map[string]string`，`NewBackend` 初始化。
- `ListSessionModels`：`model/list` 用 `struct{}{}` 作参数；跳过 `Hidden`；`ModelOption{ID: m.Model, Name: m.DisplayName}`，`DisplayName` 为空回退 `m.Model`；`IsDefault` 写 `Default`（`ProviderID` 留空）。
- `SelectSessionModel`：`modelID == ""` 报错；加锁写 `b.selectedModels[sessionID] = modelID`；provider 忽略。
- `Prompt`：加锁读 `selectedModels[sessionID]`，放进 `TurnStartParams.Model`。
- `ListSessions`：对每个 `toSession(thread)`，若 `selectedModels[thread.ID]` 存在，覆盖 `session.Model = &opencode.ModelRef{ID: model}`。
- `CreateSession`：返回前同样用 `selectedModels[resp.Thread.ID]` 覆盖。
- `toSession`：`thread.Model != ""` 时 `session.Model = &opencode.ModelRef{ID: thread.Model}`，**ProviderID 固定为空**（与列表选项同构，UI 按 id 匹配）。

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./backend/internal/agentd/codex -run 'TestListSessionModels|TestSelectSessionModel|TestListSessionsShowsPending|TestThreadModelProjects' -count=1`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add backend/internal/agentd/codex
git commit -m "feat(agentd): Codex 支持模型目录、待生效选择与当前模型投影"
```

---

### Task 5: `SessionBackend` 接口、agentd RPC 与能力清单

**Files:**
- Modify: `backend/internal/agentd/engine/engine.go`
- Modify: `backend/internal/agentd/handler/handler.go`
- Modify: `backend/internal/agentd/handler/engine.go`
- Modify: `backend/internal/agentd/runner/runner.go`
- Test: Create `backend/internal/agentd/handler/model_rpc_test.go`

**Interfaces:**
- Consumes: Task 1-4 的后端方法。
- Produces:
  - `SessionBackend.ListSessionModels(ctx, directory) (opencode.ModelCatalog, error)`
  - `SessionBackend.SelectSessionModel(ctx, sessionID, providerID, modelID string) error`
  - `handler.ModelRefParams struct { ProviderID string \`json:"provider_id,omitempty"\`; ModelID string \`json:"model_id"\` }`
  - `handler.ModelListParams struct { Engine, Directory string }`
  - `handler.SessionModelParams struct { SessionID string \`json:"session_id"\`; ModelRefParams }`
  - RPC：`model.list`、`session.model`；`session.create` 支持 `model`

- [ ] **Step 1: Write the failing tests**

用一个显式实现 `engine.SessionBackend` 的 fake（不要只嵌入接口，模型方法要能被观察）：

```go
func TestModelListRoutesToEngine(t *testing.T) {
	// fake 记录 ListSessionModels 收到的 directory；返回 catalog
	// Handle(ctx,"model.list",{"engine":"opencode","directory":"/w"})
	// 断言 fake 收到 "/w"，结果 Models 非 nil
}

func TestModelListRejectsMissingDirectory(t *testing.T) {
	// {"engine":"opencode"} -> error 包含 "directory"
}

func TestModelListRejectsNonRunningEngine(t *testing.T) {
	// 注册 dsh backend + supervisor Running=false -> 错误含 ErrEngineNotRunning
}

func TestSessionModelRoutesToOwner(t *testing.T) {
	// 先请求 session.list 或直接让 fake 记录；用 session.model 指向 dsh 会话
	// 断言 dsh fake 收到 provider_id/model_id，返回 {providerID,id}
}

func TestSessionCreateSelectsModel(t *testing.T) {
	// session.create {"engine":"opencode","directory":"/w","model":{"provider_id":"p","model_id":"m"}}
	// 断言 fake.SelectSessionModel 被调用 (p,m)，且返回 Session.Model 被填上
}

func TestCapabilitiesIncludeModelMethods(t *testing.T) {
	// runner.Capabilities() contains "model.list" 和 "session.model"
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./backend/internal/agentd/handler -run 'TestModelList|TestSessionModel|TestSessionCreateSelectsModel' -count=1`
Expected: FAIL。

- [ ] **Step 3: Implement**

- `engine/engine.go`：接口加两个方法，注释说明模型是跨引擎必选能力。
- `handler/handler.go`：加三个参数结构；dispatch 增加 `model.list` 与 `session.model`。
  - `model.list`：engine 必须在 `h.engines`；directory 必填并 `confineDirectory`；非 OpenCode 先 `engineRunning`，否则 `fmt.Errorf("model.list: engine %q is not running: %w", name, ErrEngineNotRunning)`。
  - `session.model`：`session_id`、`model_id` 必填；`h.sessionEngine``SelectSessionModel`；返回 `opencode.ModelRef{ProviderID: p.ProviderID, ID: p.ModelID}`。
- `SessionCreateParams` 加 `Model *ModelRefParams \`json:"model,omitempty"\``。创建并 `owners.put` 后，若 `p.Model != nil && p.Model.ModelID != ""`，调 `backend.SelectSessionModel`；失败返回 `fmt.Errorf("session.create: select model: %w", err)`；成功写 `session.Model = &opencode.ModelRef{...}`。
- `runner/runner.go` 的 `Capabilities()` 增加 `"model.list"`、`"session.model"`（放在 `"catalog.list"` 之后）。

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./backend/internal/agentd/handler -run 'TestModelList|TestSessionModel|TestSessionCreateSelectsModel|TestCapabilitiesIncludeModelMethods' -count=1`
Expected: PASS。

- [ ] **Step 5: 全包编译**

Run: `go build ./...`
Expected: 成功（三个 backend 都已实现接口方法）。

- [ ] **Step 6: Commit**

```bash
git add backend/internal/agentd
git commit -m "feat(agentd): 增加模型目录与会话模型 RPC"
```

---

### Task 6: 控制面模型路由

**Files:**
- Modify: `backend/internal/controlplane/api/api.go`
- Modify: `backend/internal/controlplane/api/sessions.go`
- Test: `backend/internal/controlplane/api/api_test.go`（或新增 `model_route_test.go`）

**Interfaces:**
- Consumes: `nodeRoute`、`supportsMethod`、`callAgent`、`writeAgentError`。
- Produces:
  - `GET /api/nodes/{id}/models`
  - `POST /api/sessions/{nodeID}/{sessionID}/model`
  - `POST /api/sessions` body `model: {provider_id, model_id}`

- [ ] **Step 1: Write the failing tests**

```go
func TestAPINodeModelsForwardsEngineAndDirectory(t *testing.T) {
	// node 带 capability "model.list"
	// GET /api/nodes/<id>/models?engine=dsh&directory=/w
	// 断言 agent frame.Method=="model.list"，参数是 {engine:"dsh", directory:"/w"}
}

func TestAPINodeModelsRequiresCapability(t *testing.T) {
	// 没有 model.list -> 409 capability_unavailable
}

func TestAPISessionModelForwards(t *testing.T) {
	// POST /api/sessions/<node>/<ses>/model {"provider_id":"p","model_id":"m"}
	// 断言 frame.Method=="session.model"，参数含 session_id/provider_id/model_id
}

func TestAPICreateSessionWithModelRequiresCapability(t *testing.T) {
	// node 只有 session.create、没有 session.model；带 model 的 POST -> 409
}

func TestAPICreateSessionForwardsModel(t *testing.T) {
	// node 两个能力都有；断言 session.create 参数 model 为 {providerID:"p", id:"m"}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./backend/internal/controlplane/api -run 'TestAPINodeModels|TestAPISessionModel|TestAPICreateSessionWithModel|TestAPICreateSessionForwardsModel' -count=1`
Expected: FAIL（路由不存在）。

- [ ] **Step 3: Implement**

- `api.go` 在 catalog 路由附近增加：

```go
a.nodeRoute(mux, "GET /api/nodes/{id}/models", a.handleNodeModels)
a.nodeRoute(mux, "POST /api/sessions/{nodeID}/{sessionID}/model", a.handleSessionModel)
```

- `sessions.go` 增加请求/参数结构：

```go
type sessionModelRequest struct {
	ProviderID string `json:"provider_id,omitempty"`
	ModelID    string `json:"model_id"`
}
type sessionModelRef struct {
	ProviderID string `json:"providerID,omitempty"`
	ID         string `json:"id"`
}
type modelListParams struct {
	Engine    string `json:"engine"`
	Directory string `json:"directory"`
}
type sessionModelParams struct {
	SessionID  string `json:"session_id"`
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
}
```

- `handleNodeModels`：校验 engine ∈ {opencode,dsh,codex}、directory 绝对；`supportsMethod(view,"model.list")`；`callAgent("model.list", modelListParams{...})`。
- `handleSessionModel`：decode；`model_id` 必填；`supportsMethod(view,"session.model")`；`callAgent("session.model", sessionModelParams{...})`。
- `createSessionRequest` 加 `Model *sessionModelRequest \`json:"model,omitempty"\``；`sessionCreateParams` 加 `Model *sessionModelRef`。`handleCreateSession` 在 capability 检查后，若 `req.Model != nil` 且 `req.Model.ModelID == ""` 返回 400；若 `req.Model != nil` 且 `!supportsMethod(view,"session.model")` 返回 409；否则透传 `&sessionModelRef{ProviderID: req.Model.ProviderID, ID: req.Model.ModelID}`。

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./backend/internal/controlplane/api -run 'TestAPINodeModels|TestAPISessionModel|TestAPICreateSessionWithModel|TestAPICreateSessionForwardsModel' -count=1`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add backend/internal/controlplane/api
git commit -m "feat(controlplane): 增加模型目录与会话模型路由"
```

---

### Task 7: `@lework/api` 类型、客户端与发送辅助

**Files:**
- Modify: `frontend/packages/api/src/types.ts`
- Modify: `frontend/packages/api/src/client.ts`
- Modify: `frontend/packages/api/src/index.ts`
- Create: `frontend/packages/api/src/models.ts`
- Test: `frontend/packages/api/src/models.test.ts`
- Modify: `frontend/apps/mobile/src/composer/send.ts`
- Test: `frontend/apps/mobile/src/composer/send.test.ts`
- Modify: `frontend/packages/control-ui/src/sessions/create-and-send.ts`

**Interfaces:**
- Produces:
  - `export interface ModelRef { providerID?: string; id: string }`
  - `export interface ModelOption { providerID?: string; id: string; name: string }`
  - `export interface ModelCatalog { models: ModelOption[]; default?: ModelRef | null }`
  - `Session.model?: ModelRef | null`
  - `ApiClient.listNodeModels(node, engine, directory): Promise<ModelCatalog>`
  - `ApiClient.selectSessionModel(node, session, model): Promise<ModelRef>`
  - `ApiClient.createSession(node, directory, engine?, model?): Promise<Session>`
  - `isCurrentModel(option, current): boolean`（providerID 为空时只比 id）
  - `groupModels(catalog): { group: string; models: ModelOption[] }[]`（空 provider 归「默认」）
  - `sendToProject(..., engine?, commandName?, model?)`；`CreateAndSendInput.model?: ModelRef`

- [ ] **Step 1: 先写失败的 helper 测试与类型**

`frontend/packages/api/src/models.test.ts`：

```ts
import { describe, expect, it } from "vitest";
import { groupModels, isCurrentModel } from "./models";

describe("isCurrentModel", () => {
	it("空 provider 按 id 匹配（Codex）", () => {
		expect(isCurrentModel({ id: "gpt-x", name: "GPT X" }, { id: "gpt-x" })).toBe(true);
	});
	it("有 provider 时同时比 provider 和 id", () => {
		expect(
			isCurrentModel({ providerID: "p", id: "m", name: "M" }, { providerID: "q", id: "m" }),
		).toBe(false);
	});
});

describe("groupModels", () => {
	it("按 providerID 分组，空 provider 归默认", () => {
		expect(
			groupModels({
				models: [
					{ providerID: "p", id: "m1", name: "M1" },
					{ id: "c1", name: "C1" },
				],
			}).map((group) => group.group),
		).toEqual(["p", "默认"]);
	});
});
```

在 `types.ts` 加类型和 `Session.model`；在 `client.ts` 的 `ApiClient` 加方法声明与类型 import；把 `createSession` 签名加 `model?: ModelRef | null`。

Run: `pnpm --filter @lework/api test -- models`
Expected: FAIL，`./models` 不存在。

- [ ] **Step 2: 实现纯函数 helper 并导出**

`frontend/packages/api/src/models.ts`：

```ts
import type { ModelCatalog, ModelOption, ModelRef } from "./types";

export function isCurrentModel(
	option: ModelOption,
	current: ModelRef | null | undefined,
): boolean {
	if (!current) return false;
	return option.providerID
		? option.providerID === current.providerID && option.id === current.id
		: option.id === current.id;
}

export function groupModels(
	catalog: ModelCatalog,
): { group: string; models: ModelOption[] }[] {
	const order: string[] = [];
	const groups = new Map<string, ModelOption[]>();
	for (const model of catalog.models) {
		const key = model.providerID || "默认";
		if (!groups.has(key)) {
			groups.set(key, []);
			order.push(key);
		}
		groups.get(key)!.push(model);
	}
	return order.map((group) => ({ group, models: groups.get(group)! }));
}
```

`index.ts` 加 `export * from "./models";`。

Run: `pnpm --filter @lework/api test -- models`
Expected: PASS。

- [ ] **Step 3: 实现客户端**

`createSession` 实现：

```ts
createSession: (node, directory, engine, model) =>
	request<Session>("/api/sessions", {
		method: "POST",
		body: JSON.stringify({
			node_id: node,
			directory,
			engine,
			model: model ? { provider_id: model.providerID, model_id: model.id } : undefined,
		}),
	}),
```

`listNodeModels`：`GET /api/nodes/${encodeURIComponent(node)}/models${query({ engine, directory })}`。
`selectSessionModel`：`POST /api/sessions/${node}/${session}/model`，body `{provider_id: model.providerID, model_id: model.id}`。

- [ ] **Step 4: 透传发送辅助**

`sendToProject` 的 `model?: ModelRef` 加在**参数末尾**（`commandName?` 之后），避免破坏现有位置参数；调用 `client.createSession(nodeID, directory, engine, model)`。
`CreateAndSendInput` 加 `model?: ModelRef`，`createSessionAndSend` 透传。
更新 `frontend/apps/mobile/src/composer/send.test.ts`：新增一条断言，传 model 时 `createSession` 收到该 model。

- [ ] **Step 5: 验证**

Run: `pnpm --filter @lework/api test`
Expected: PASS。
Run: `pnpm --filter @lework/api typecheck`
Expected: PASS。
Run: `pnpm -r typecheck`
Expected: PASS（新参数都是可选的；`sendToProject` 的 model 加在末尾，不破坏调用方）。

- [ ] **Step 6: Commit**

```bash
git add frontend/packages/api frontend/apps/mobile/src/composer/send.ts frontend/apps/mobile/src/composer/send.test.ts frontend/packages/control-ui/src/sessions/create-and-send.ts
git commit -m "feat(api): 增加模型目录、会话模型接口与选择器纯函数"
```

---

### Task 8: 移动端模型选择

**Files:**
- Modify: `frontend/apps/mobile/src/session/engine.ts`
- Test: `frontend/apps/mobile/src/session/engine.test.ts`
- Create: `frontend/apps/mobile/src/session/model.ts`
- Test: `frontend/apps/mobile/src/session/model.test.ts`
- Modify: `frontend/apps/mobile/src/ui/option-sheet.tsx`
- Modify: `frontend/apps/mobile/src/ui/global-composer.tsx`
- Modify: `frontend/apps/mobile/app/index.tsx`
- Modify: `frontend/apps/mobile/app/projects/[key].tsx`
- Modify: `frontend/apps/mobile/app/session/[node]/[id].tsx`

**Interfaces:**
- Produces:
  - `hasModelSelection(node): boolean`（`capabilities.includes("model.list")`）
  - `groupModels(catalog): { group: string; items: OptionSheetItem[] }[]` 或等价的纯函数
  - `isCurrentModel(option, ref): boolean`（providerID 为空时只比 id）
  - `OptionSheetItem.group?: string`
  - `GlobalComposerProps.modelLabel?`、`onPickModel?`

- [ ] **Step 1: Write the failing helper tests**

```ts
// model.test.ts
it("空 provider 按 id 匹配（Codex）", () => {
	expect(isCurrentModel({ id: "gpt-x", name: "GPT X" }, { id: "gpt-x" })).toBe(true);
});
it("有 provider 时同时比 provider 和 id", () => {
	expect(isCurrentModel({ providerID: "p", id: "m", name: "M" }, { providerID: "q", id: "m" })).toBe(false);
});
it("按 providerID 分组，空 provider 归默认", () => {
	expect(groupModels({ models: [
		{ providerID: "p", id: "m1", name: "M1" },
		{ id: "c1", name: "C1" },
	] }).map(g => g.group)).toEqual(["p", "默认"]);
});
```

`engine.test.ts` 增加：`hasModelSelection({ capabilities: ["model.list"] }) === true`，空能力为 false。

- [ ] **Step 2: Run tests to verify they fail**

Run: `pnpm --filter @lework/mobile test -- model`
（若过滤参数不支持，直接 `pnpm --filter @lework/mobile test`。）
Expected: FAIL，模块/函数不存在。

- [ ] **Step 3: Implement helpers**

`src/session/model.ts`：

```ts
import type { ModelCatalog, ModelOption, ModelRef } from "@lework/api";

export function isCurrentModel(option: ModelOption, current: ModelRef | null | undefined): boolean {
	if (!current) return false;
	return option.providerID
		? option.providerID === current.providerID && option.id === current.id
		: option.id === current.id;
}

export function groupModels(catalog: ModelCatalog): { group: string; models: ModelOption[] }[] {
	const order: string[] = [];
	const groups = new Map<string, ModelOption[]>();
	for (const model of catalog.models) {
		const key = model.providerID || "默认";
		if (!groups.has(key)) { groups.set(key, []); order.push(key); }
		groups.get(key)!.push(model);
	}
	return order.map((group) => ({ group, models: groups.get(group)! }));
}
```

`engine.ts` 加 `hasModelSelection`。

- [ ] **Step 4: OptionSheet 支持分组**

`OptionSheetItem` 加 `group?: string`；在 `props.items.map` 里用 `Fragment` 包住，当前 item 的 group 与上一个不同时先渲染 `<Text style={styles.groupHeader}>{item.group}</Text>`；补 `groupHeader` 样式（小号、muted）。保持现有 item 渲染不变。

- [ ] **Step 5: GlobalComposer 与页面接入**

- `global-composer.tsx`：props 加 `modelLabel?: string`、`onPickModel?`。按现有 engine chip 的内联 `Pressable` 样式（该组件没有用 `ComposerChip`）在 engine chip 之后加一个「模型 · {modelLabel ?? "默认"} ▾」的 chip；仅当 `onPickModel` 存在时渲染。
- 首页 `app/index.tsx`：`model` state；`modelOpen`/`modelLoading`/`modelError`；`hasModelSelection(activeNode)` 为真时在 `ComposerBar` 里加 `ComposerChip label="模型"`。打开时 `client.listNodeModels(nodeID, effectiveEngine, target.directory)`；OptionSheet items 由 `groupModels` 展开并带 `group`；选中后 `setModel`。切换引擎/项目时 `setModel(null)`。`sendToProject` 传 `model`。
- `projects/[key].tsx`：同样的 state 与 OptionSheet；`GlobalComposer` 传 `modelLabel`/`onPickModel`；发送时传 model。
- `session/[node]/[id].tsx`：`localModel` state，初始为 `current.model ?? null`；`GlobalComposer` 的 `modelLabel` 显示 `current.model?.id` 或已选 `name`；打开时用 `current.directory` 拉 catalog；选中后调 `client.selectSessionModel(nodeID, sessionID, {providerID, id})`，成功后 `setLocalModel`。Codex 的 OptionSheet `subtitle` 加「下一轮生效」。
- 所有拉取失败在 OptionSheet 用 `emptyText` 或 `subtitle` 展示错误；不要弹全局 Alert，不要阻断发送。

- [ ] **Step 6: 验证**

Run: `pnpm --filter @lework/mobile test`
Expected: PASS（含新增 model/engine 测试）。
Run: `pnpm --filter @lework/mobile typecheck`
Expected: PASS。

- [ ] **Step 7: Commit**

```bash
git add frontend/apps/mobile
git commit -m "feat(mobile): 输入框支持选择会话模型"
```

---

### Task 9: 网页控制面模型选择

**Files:**
- Modify: `frontend/packages/control-ui/src/engines.ts`
- Test: `frontend/packages/control-ui/src/engines.test.ts`
- Create: `frontend/packages/control-ui/src/components/model-picker.tsx`
- Create: `frontend/packages/control-ui/src/models.ts`
- Test: `frontend/packages/control-ui/src/models.test.ts`
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/new-task-view.tsx`
- Modify: `frontend/packages/control-ui/src/console-app/control-plane/project-view.tsx`
- Modify: `frontend/packages/control-ui/src/components/session-panel.tsx`
- Test: `frontend/packages/control-ui/src/components/session-panel.test.tsx`

**Interfaces:**
- Produces:
  - `hasModelSelection(node): boolean`
  - `models.ts`：`isCurrentModel(option, ref)`、`groupModels(catalog)`（与移动端同语义）
  - `ModelPicker` props：`{ nodeID, engine, directory, value: ModelRef|null, disabled?, onSelect: (model: ModelOption) => void }`；内部用 `useControlApi()` 拉列表，Popover 展示分组、loading、error、空态。

- [ ] **Step 1: Write the failing tests**

```ts
// models.test.ts：与移动端相同的三条断言（空 provider 按 id、有 provider 同时比、分组）
// engines.test.ts：hasModelSelection 为真/假
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `pnpm --filter @lework/control-ui test -- models`
Expected: FAIL。

- [ ] **Step 3: Implement helpers**

`models.ts` 复制移动端 `isCurrentModel`/`groupModels` 的语义（前端两个包不共享业务模块，保持小函数各自一份）。
`engines.ts` 加 `hasModelSelection`。

- [ ] **Step 4: Implement `ModelPicker`**

用 `@lework/ui/components/ui/popover`（参考 `node-color-picker.tsx`）和 `Button`。打开时 `client.listNodeModels(nodeID, engine, directory)`；`groupModels` 渲染分组标题；每项显示 `name || id`；当前项加 `selected` 样式；`catalog.default` 标「默认」。`loading` 显示骨架/文案，`error` 显示错误一行，空列表显示「该引擎没有可用模型」。选择后调用 `onSelect(model)` 并关闭。Codex 时底部显示「下一轮生效」。

- [ ] **Step 5: 接入三个页面**

- `new-task-view.tsx`：`model` state；引擎/项目变化时重置 null；`hasModelSelection(selectedNode)` 时在 engine 按钮旁渲染 `ModelPicker`；`createSessionAndSend` 的 input 带 `model`。
- `project-view.tsx`：同上，使用 `targetNode` 与项目目录。
- `session-panel.tsx`：`localModel` state，初值 `session.model ?? null`；引擎徽标旁渲染 `ModelPicker`，`onSelect` 调 `client.selectSessionModel(nodeID, session.id, {providerID: model.providerID, id: model.id})`，成功后更新 `localModel`；失败用现有错误提示方式（不阻断其他操作）。
- `session-panel.test.tsx`：现有测试能力为空，chip 应不出现；补一条能力含 `model.list` 时出现「模型」入口的断言（mock client 返回空 catalog 即可）。

- [ ] **Step 6: 验证**

Run: `pnpm --filter @lework/control-ui test`
Expected: PASS。
Run: `pnpm --filter @lework/control-ui typecheck`
Expected: PASS。

- [ ] **Step 7: Commit**

```bash
git add frontend/packages/control-ui
git commit -m "feat(control-ui): 会话输入与分析面板支持选择模型"
```

---

### Task 10: 文档与全量验证

**Files:**
- Modify: `docs/opencode/19-控制面能力对齐清单.md`
- Modify: `docs/design/2026-12-05-model-selection-design.md`（状态改为「已实现」）

**Interfaces:**
- Consumes: 全部前序任务。

- [ ] **Step 1: 更新能力清单**

把 `19-控制面能力对齐清单.md` 里「模型列表 / 默认模型」「会话模型切换」两行的状态从 ⬜ 改为 ✅，实现列写 `model.list` / `session.model`。

- [ ] **Step 2: 后端全量检查**

```bash
gofmt -s -w .
gofmt -l .        # 必须为空
go vet ./...
go build ./...
go test -p 1 ./...
```

Expected: 全部通过；`gofmt -l .` 无输出。

- [ ] **Step 3: 前端全量检查**

```bash
cd frontend
pnpm install --frozen-lockfile --ignore-scripts
pnpm -r typecheck
pnpm -r test
pnpm --filter @lework/control-plane build
```

Expected: 全部通过。

- [ ] **Step 4: 手工冒烟（本机）**

- `opencode serve` 已运行时，网页新任务页出现「模型」入口，列表含 `yygullm/deepseek-flash`；新建会话后会话页显示该模型；切换后刷新仍显示。
- DSH 节点上列表按 provider 分组；Codex 节点选择后提示「下一轮生效」，刷新仍显示所选模型。
- 停掉引擎后打开选择器，显示「引擎未启动」，发送仍可用默认。

- [ ] **Step 5: Commit**

```bash
git add docs/opencode/19-控制面能力对齐清单.md docs/design/2026-12-05-model-selection-design.md
git commit -m "docs: 更新模型选择能力清单与设计状态"
```

---

## Self-Review

- **Spec coverage:** 三个引擎的列表/切换/当前模型 → Task 1-4；agentd RPC 与能力 → Task 5；控制面路由与 409 → Task 6；`@lework/api` → Task 7；移动端 → Task 8；网页 → Task 9；文档与验证 → Task 10。
- **Type consistency:** `ModelRef{ProviderID, ID}` 在 Go/TS 一致；agentd 请求参数用 `provider_id/model_id`，响应与 `Session.model` 用 `providerID/id`；`ListSessionModels`/`SelectSessionModel` 命名在接口与三个后端一致。
- **Review Focus tests:** OpenCode 请求体（Task 2）、Codex 待生效覆盖（Task 4）、旧节点 409（Task 6）、DSH 部分失败（Task 3）、前端空/错误态（Task 8/9）。
