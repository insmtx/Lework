# 电脑设置：OpenCode 模型与 Provider 管理实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在手机「我的电脑 → 某台电脑 → 设置」里管理该节点 OpenCode 的默认模型、自定义 OpenAI 兼容 Provider 与 API key。

**Architecture:** 节点 agent 用 `OPENCODE_CONFIG` 注入一份 lework 独占的 overlay 文件，承载 `model` 与自定义 `providers`；key 只通过 OpenCode credential API 写入。手机经控制面转发 6 个 agent RPC；每次写入后 reload 并轮询到生效，失败回滚。

**Tech Stack:** Go 1.25（net/http、GORM 不涉及）、OpenCode v2.4.3 HTTP API、Expo/React Native、TypeScript、vitest。

**Spec:** `docs/design/2026-12-05-node-model-settings-design.md`

## Global Constraints

- 不改用户 `~/.config/opencode`；只写 lework state 目录下的 `opencode-managed.json`。
- API key 不落库、不写日志、不进错误文案、不回传手机；`Credential` 结构体不包含 `value` 字段。
- 库代码禁止 `panic`；错误用 `fmt.Errorf("...: %w", err)` 包装。
- 移动端是一等公民；网页入口本期不做。
- 配置写入在 `overlayActive=false` 时返回 `overlay_inactive`；OpenCode 未运行时返回 `opencode_stopped`。
- reload 轮询：间隔 400ms，上限 5 秒；测试中可缩短。
- Provider ID 只允许 `[a-z0-9][a-z0-9-]*`，最长 64；baseURL 只接受 `http` / `https`。
- 提交前按 AGENTS.md：`gofmt -s -w .`、`go vet ./...`、`go build ./...`、`go test -p 1 ./...`；前端 `pnpm -r typecheck` 与 `pnpm -r test`。

## Review Focus

1. **密钥泄漏**：snapshot、错误、日志、控制面转发都不能出现 key 明文。
2. **部分写入**：overlay 写成功但 key 写失败、reload 超时、两个操作连点，必须回到可解释状态。
3. **服务状态误判**：OpenCode 进程已死、attach 外部实例、用户自设 `OPENCODE_CONFIG`，都不能显示成功或给出无效按钮。
4. **非法输入**：Provider ID 路径穿越、`file://` baseURL、超长 key/模型名、删除正在被默认模型使用的 Provider。
5. **Provider 覆盖**：新增的自定义 Provider ID 与已有内置 Provider 同名时不能静默覆盖。

---

### Task 1: 定位 overlay 文件

**Files:**
- Modify: `backend/internal/agentd/servicefile/servicefile.go`
- Test: `backend/internal/agentd/servicefile/servicefile_test.go`

**Interfaces:**
- Consumes: 无。
- Produces: `servicefile.ManagedConfigPath() (string, error)`，返回 `$XDG_STATE_HOME/lework/opencode-managed.json`（未设置时 `~/.local/state/lework/opencode-managed.json`）。

- [ ] **Step 1: 写失败测试**

```go
func TestManagedConfigPathUsesXDGState(t *testing.T) {
    t.Setenv("XDG_STATE_HOME", "/tmp/state")
    got, err := ManagedConfigPath()
    if err != nil { t.Fatal(err) }
    if got != "/tmp/state/lework/opencode-managed.json" { t.Fatalf("path = %q", got) }
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/agentd/servicefile -run TestManagedConfigPathUsesXDGState -v`
Expected: FAIL（`ManagedConfigPath` 未定义）。

- [ ] **Step 3: 实现**

在 `servicefile.go` 的文件名常量旁加 `managedConfigFileName = "opencode-managed.json"`，实现：

```go
// ManagedConfigPath returns the overlay file the agent passes to OpenCode via
// OPENCODE_CONFIG. It sits next to the published endpoint so both follow the
// same per-user state rules.
func ManagedConfigPath() (string, error) {
    return statePath(managedConfigFileName)
}
```

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/agentd/servicefile -run TestManagedConfigPathUsesXDGState -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/agentd/servicefile/servicefile.go backend/internal/agentd/servicefile/servicefile_test.go
git commit -m "feat(agentd): 增加 OpenCode overlay 文件路径"
```

---

### Task 2: overlay 读写与校验

**Files:**
- Create: `backend/internal/agentd/modelconfig/overlay.go`
- Test: `backend/internal/agentd/modelconfig/overlay_test.go`

**Interfaces:**
- Consumes: 无。
- Produces:
  - `type Config struct { Model string; Providers map[string]Provider }`
  - `type Provider struct { Name string; Package string; Settings Settings; Models map[string]Model }`
  - `type Settings struct { BaseURL string }`
  - `type Model struct { ModelID string; Name string }`
  - `func New(path string) *Store`
  - `func (s *Store) Path() string`
  - `func (s *Store) Ensure() error`（文件不存在时写 `{}`）
  - `func (s *Store) Load() (Config, error)`（文件不存在返回零值）
  - `func (s *Store) Save(Config) error`（临时文件 + rename，0600）
  - `func NewProvider(id, name, baseURL, modelID, modelName string) Provider`
  - `func ValidateProviderID(string) error`
  - `func ValidateBaseURL(string) error`

- [ ] **Step 1: 写失败测试**

覆盖：缺失文件 `Load` 返回零值；`Ensure` 后文件存在；`Save`→`Load` 往返；`NewProvider` 固定 `Package == "@opencode/ai/providers/openai-compatible"` 且 model 以 `modelID` 为键；`ValidateProviderID` 表驱动（`deepseek`/`my-proxy` 通过，`A`、`-x`、`a_b`、65 字符失败）；`ValidateBaseURL` 表驱动（`https://x/v1`、`http://127.0.0.1:1/v1` 通过，`ftp://x`、`file:///x`、空 host 失败）。

```go
func TestSaveLoadRoundTrip(t *testing.T) {
    path := filepath.Join(t.TempDir(), "opencode-managed.json")
    store := New(path)
    cfg := Config{Model: "p/m", Providers: map[string]Provider{"p": NewProvider("p", "P", "https://x/v1", "m", "M")}}
    if err := store.Save(cfg); err != nil { t.Fatal(err) }
    got, err := store.Load()
    if err != nil { t.Fatal(err) }
    if got.Model != "p/m" || got.Providers["p"].Models["m"].Name != "M" { t.Fatalf("roundtrip = %+v", got) }
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/agentd/modelconfig -v`
Expected: FAIL（包/符号不存在）。

- [ ] **Step 3: 实现**

`Load` 用 `os.ReadFile`；`fs.ErrNotExist` 返回零值 `Config`。`Save` 用 `os.MkdirAll(dir, 0o700)` + `os.CreateTemp` + `json.MarshalIndent` + `os.Rename`，`defer os.Remove(tmp)`。`Ensure` 在 `Load` 返回错误 `fs.ErrNotExist` 时 `Save(Config{})`；`Load` 已吸收缺失，因此 `Ensure` 直接检查 `os.Stat`，缺失才写。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/agentd/modelconfig -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/agentd/modelconfig
git commit -m "feat(agentd): 增加 OpenCode 托管配置 overlay"
```

---

### Task 3: OpenCode 模型/凭据客户端

**Files:**
- Create: `backend/internal/agentd/opencode/model.go`
- Test: `backend/internal/agentd/opencode/model_test.go`

**Interfaces:**
- Consumes: `(*Client).doJSON`、`doData`、`doJSONAt`。
- Produces（`opencode` 包）：

```go
type Provider struct { ID, Name, Activation, IntegrationID, Package string }
type Model struct { ID, ModelID, ProviderID, Name string }
type Credential struct { ID, IntegrationID, Label string; Active bool } // 无 value
type CredentialInput struct { IntegrationID, Label string; Value CredentialValue; Activate bool }
type CredentialValue struct { Type, Key string }
type Integration struct { ID, Name string; Methods []IntegrationMethod }
type IntegrationMethod struct { Type string }
type ConfigEntry struct { Type, Path string }

func (c *Client) ListProviders(ctx context.Context, directory string) ([]Provider, error)
func (c *Client) ListModels(ctx context.Context, directory string) ([]Model, error)
func (c *Client) DefaultModel(ctx context.Context, directory string) (*Model, error)
func (c *Client) ListCredentials(ctx context.Context) ([]Credential, error)
func (c *Client) CreateCredential(ctx context.Context, in CredentialInput) (Credential, error)
func (c *Client) DeleteCredential(ctx context.Context, id string) error
func (c *Client) ListIntegrations(ctx context.Context, directory string) ([]Integration, error)
func (c *Client) ConfigEntries(ctx context.Context, directory string) ([]ConfigEntry, error)
func (c *Client) Reload(ctx context.Context) error
```

- [ ] **Step 1: 写失败测试**

用 `httptest.NewServer`，断言：
- `ListProviders` 请求 `GET /api/provider?location[directory]=%2Fwork` 并解出 `{data:[...]}`。
- `DefaultModel` 对 `{"location":{},"data":null}` 返回 `(nil, nil)`。
- `CreateCredential` 发送 `{"integrationID":"p","label":"lework","value":{"type":"key","key":"sk-x"},"activate":true}`，返回结构体不含 key。
- `DeleteCredential` 用 `DELETE /api/credential/cred_1`。
- `Reload` 用 `POST /api/location/reload`，204 时返回 nil。
- `ListIntegrations` 解出 `methods`。
- `ConfigEntries` 解出 `[{type:"document",path:"/x"}]`。

```go
func TestCreateCredentialOmitsKeyFromResult(t *testing.T) {
    // server 返回 {"data":{"id":"c1","integrationID":"p","label":"lework","active":true,"value":{"type":"key","key":"sk-secret"}}}
    // got, _ := client.CreateCredential(...)
    // b, _ := json.Marshal(got); if strings.Contains(string(b), "sk-secret") { t.Fatal("key leaked") }
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/agentd/opencode -run 'Test(Model|Credential|Integration|Config)' -v`
Expected: FAIL（符号不存在）。

- [ ] **Step 3: 实现**

`directory` 查询统一用 `url.Values{"location[directory]": {directory}}`。`DefaultModel` 手工解码 `{data: *Model}` 以接受 `null`。`Reload` 用 `doJSON(ctx, POST, "/api/location/reload", nil, nil)`。`CreateCredential` 用 `doData`。`ConfigEntries` 用 `doJSON`（无 data 信封）。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/agentd/opencode -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/agentd/opencode/model.go backend/internal/agentd/opencode/model_test.go
git commit -m "feat(opencode): 增加模型与凭据客户端"
```

---

### Task 4: agent snapshot RPC

**Files:**
- Modify: `backend/internal/agentd/handler/handler.go`
- Create: `backend/internal/agentd/handler/model.go`
- Modify: `backend/internal/agentd/handler/handler_test.go`
- Modify: `backend/internal/agentd/runner/runner.go`
- Test: `backend/internal/agentd/handler/model_test.go`

**Interfaces:**
- Consumes: Task 2 的 `modelconfig.Store`；Task 3 的客户端方法。
- Produces:
  - `func WithModelConfig(path string, managedConfig, attachOnly bool) Option`
  - `type ModelSnapshot`、`ModelServiceState`、`ModelRef`、`ProviderView`、`ModelOption`、`CredentialView`、`IntegrationView`（JSON 字段与设计 §8.1 一致）
  - handler 方法 `modelSnapshot(ctx) (ModelSnapshot, error)`
  - 分发 `model.snapshot`
  - capabilities 增加 `model.snapshot`

- [ ] **Step 1: 写失败测试**

`fakeOpenCode` 增加字段：健康错误、providers、models、default、credentials、integrations、configEntries，以及记录 directory 的调用字段。`fakeSupervisor` 设置 `running`。

```go
func TestModelSnapshotFiltersCredentialKeys(t *testing.T) {
    openCode := &fakeOpenCode{
        credentials: []opencode.Credential{{ID: "c1", IntegrationID: "deepseek", Label: "lework", Active: true}},
        configEntries: []opencode.ConfigEntry{{Type: "document", Path: overlayPath}},
    }
    h := New(openCode, &fakeSupervisor{status: supervisor.Status{Running: true, Mode: "managed"}},
        WithModelConfig(overlayPath, true, false))
    got, err := h.Handle(context.Background(), "model.snapshot", nil)
    raw, _ := json.Marshal(got)
    if strings.Contains(string(raw), "sk-") || strings.Contains(string(raw), "\"value\"") {
        t.Fatalf("snapshot leaked credential payload: %s", raw)
    }
}
```

另测：`Health` 失败时返回 `service.running=false` 且不调用列表；`overlayActive` 仅当 configEntries 含 overlay 路径。

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/agentd/handler -run TestModelSnapshot -v`
Expected: FAIL（符号不存在）。

- [ ] **Step 3: 实现**

1. `OpenCodeAPI` 增加 Task 3 的 9 个方法与 `Health(ctx) error`；`fakeOpenCode` 补空实现。
2. `Handler` 增加字段 `modelStore *modelconfig.Store`、`managedConfig`、`attachOnly bool`、`modelPollInterval`、`modelPollTimeout`；`New` 设默认 400ms / 5s。
3. `modelSnapshot`：
   - `Health` 用 2 秒子 context；失败 → `Service{Running:false}`，其余空。
   - `overlayActive` = `ConfigEntries` 中存在 `cfg.Path == store.Path()`。
   - 依次调用 provider/model/default/credential/integration（agent 请求本身已串行）。
   - Provider 列表按 `/api/provider` ∪ overlay ID ∪ 凭据 integrationID 去重；`Managed`、`HasKey` 分别标记。
   - Integrations 只保留 `methods` 含 `type=="key"` 的项。
   - 凭据只映射元数据。
4. 分发与 `runner.Capabilities()` 加 `model.snapshot`。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/agentd/handler -run TestModelSnapshot -v && go test ./backend/internal/agentd/runner -run TestHelloCapabilities -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/agentd/handler backend/internal/agentd/runner/runner.go
git commit -m "feat(agentd): 增加模型配置快照 RPC"
```

---

### Task 5: agent 写入 RPC 与回滚

**Files:**
- Modify: `backend/internal/agentd/handler/model.go`
- Modify: `backend/internal/agentd/handler/handler.go`
- Modify: `backend/internal/agentd/handler/handler_test.go`
- Test: `backend/internal/agentd/handler/model_write_test.go`

**Interfaces:**
- Consumes: Task 2、Task 4。
- Produces:
  - `DefaultModelParams{Model *string}`
  - `ProviderSaveParams{ID,Name,BaseURL,ModelID,ModelName,Key string}`（JSON `id`,`name`,`base_url`,`model_id`,`model_name`,`key`）
  - `ProviderDeleteParams{ID string}`
  - `CredentialSaveParams{ProviderID,Key string}`（`provider_id`,`key`）
  - `CredentialDeleteParams{CredentialID string}`（`credential_id`）
  - 分发 `model.default.set`、`provider.save`、`provider.delete`、`credential.save`、`credential.delete`
  - capabilities 增加对应 5 项

- [ ] **Step 1: 写失败测试**

用 `fakeOpenCode` 的可变响应模拟 reload 前后状态。测试：
- `model.default.set` 成功后 overlay 中 `Model == "p/m"`；传 `null` 时字段被移除。
- `overlayActive=false` 时 `provider.save` 返回错误文本含 `overlay_inactive`，且 overlay 未变。
- `attachOnly=true` 时配置写入返回错误文本含 `overlay_inactive`。
- `provider.save` 带 key：overlay 与 credential 都写入；若 reload 轮询超时，overlay 恢复旧值且新凭据被删除。
- Provider ID 非法、baseURL 非法时返回错误且不写文件。
- 新增 Provider 的 ID 与已有非托管 Provider/integration 冲突时返回错误文本含 `provider_exists`，overlay 未变。
- 删除 Provider 时 overlay 默认模型指向它 → 默认模型被清除。
- 删除自定义 Provider：overlay 项消失，凭据删除为 best-effort。
- 凭据删除失败不回滚（返回错误）。

```go
func TestProviderSaveRollsBackOnReloadTimeout(t *testing.T) {
    // 预置旧 overlay；fake 的 models 永远不出现新 provider；
    // h.modelPollTimeout = 20 * time.Millisecond
    _, err := h.Handle(ctx, "provider.save", mustJSON(ProviderSaveParams{ID:"p",Name:"P",BaseURL:"https://x/v1",ModelID:"m",ModelName:"M",Key:"sk-x"}))
    if err == nil { t.Fatal("want reload timeout") }
    cfg, _ := store.Load()
    if _, ok := cfg.Providers["p"]; ok { t.Fatal("overlay not rolled back") }
    if len(openCode.deletedCredentials) != 1 { t.Fatal("new credential not removed") }
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/agentd/handler -run 'Test(ModelDefault|ProviderSave|ProviderDelete|Credential)' -v`
Expected: FAIL（方法未实现）。

- [ ] **Step 3: 实现**

- 写入前统一：`requireModelStore`、`Health` 检查、`overlayActive` 检查。
- `waitFor(ctx, ok)`：按 `modelPollInterval` 轮询到 `modelPollTimeout`；`ok` 内部忽略瞬时查询错误。
- 每次成功写入后调用 `Reload`，再 `waitFor`；超时按设计 §8.6 回滚并再次 `Reload`。
- `provider.save` 的 key 用 `CredentialInput{IntegrationID: id, Label: "lework", Value: CredentialValue{Type:"key",Key:key}, Activate:true}`。
- 新增前若 `id` 已存在于 `/api/provider` 或 `/api/integration` 且不在 overlay 中，返回 `provider_exists`；编辑已托管项不受影响。
- `provider.delete` 的顺序：改 overlay（默认模型指向它时一并清除）→ reload/等待 Provider 消失 → best-effort 删凭据。reload 超时先恢复 overlay，不动凭据。
- `credential.save` 轮询条件：该 Provider 的模型数 > 0 或凭据已 active；超时删除新凭据。
- 校验用 Task 2 的 `ValidateProviderID` / `ValidateBaseURL`，并限制 key/name/model 长度 ≤ 512/128/128。
- 错误文案不含 key；`decodeParams` 失败沿用现有语义。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/agentd/handler -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/agentd/handler
git commit -m "feat(agentd): 增加模型配置写入与回滚"
```

---

### Task 6: 控制面路由

**Files:**
- Create: `backend/internal/controlplane/api/model_config.go`
- Modify: `backend/internal/controlplane/api/api.go`
- Test: `backend/internal/controlplane/api/model_config_test.go`

**Interfaces:**
- Consumes: Task 4/5 的 RPC；`nodeRoute`、`callAgent`、`supportsMethod`、`writeAgentError`、`decodeRequest`。
- Produces（HTTP）：
  - `GET /api/nodes/{id}/model-config`
  - `PUT /api/nodes/{id}/model-config/default`
  - `PUT /api/nodes/{id}/model-config/providers/{providerID}`
  - `DELETE /api/nodes/{id}/model-config/providers/{providerID}`
  - `POST /api/nodes/{id}/model-config/credentials`
  - `DELETE /api/nodes/{id}/model-config/credentials/{credentialID}`

- [ ] **Step 1: 写失败测试**

使用 `testEnv` + `replyOK`：
- 旧 agent 无 `model.snapshot` 能力 → 409 `capability_unavailable`。
- 节点离线 → 409 `node_offline`。
- GET 转发 `model.snapshot` 且无参数。
- PUT default 转发 `{model:"p/m"}`；`null` 原样转发。
- PUT provider 把路径参数写入 `id`，body 的 `name/base_url/model_id/model_name/key` 透传。
- DELETE credential 路径参数写入 `credential_id`。
- 非成员 → 404。

```go
func TestNodeModelConfigRequiresCapability(t *testing.T) {
    env := newTestEnv(t)
    rec, _, _ := env.addNodeWithCapabilities("old", []string{"session.list"})
    got := env.do("GET", "/api/nodes/"+rec.ID+"/model-config", "")
    if got.Code != http.StatusConflict { t.Fatalf("status = %d", got.Code) }
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/internal/controlplane/api -run TestNodeModelConfig -v`
Expected: FAIL（路由不存在，404）。

- [ ] **Step 3: 实现**

每个 handler 先 `findNode` → `supportsMethod(view, "model.snapshot")`；写接口 `decodeRequest` 到专用 struct（无 map），把路径参数并入后 `callAgent`。路由注册在 `api.go` 的节点路由段。请求体结构：

```go
type modelDefaultRequest struct { Model *string `json:"model"` }
type modelProviderRequest struct { Name, BaseURL, ModelID, ModelName, Key string } // json: name/base_url/model_id/model_name/key
type modelCredentialRequest struct { ProviderID, Key string } // provider_id/key
```

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/controlplane/api -run TestNodeModelConfig -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/controlplane/api
git commit -m "feat(controlplane): 转发节点模型配置接口"
```

---

### Task 7: 启动时注入 overlay

**Files:**
- Modify: `backend/cmd/lework/agent_run.go`
- Modify: `backend/cmd/lework/agent_endpoint_test.go`（或新增 `agent_overlay_test.go`）
- Test: `backend/cmd/lework/agent_overlay_test.go`

**Interfaces:**
- Consumes: Task 1、Task 2、Task 4 的 `handler.WithModelConfig`。
- Produces:
  - `agentEndpoint.ManagedConfig bool`
  - `resolveAgentEndpoint` 在 spawn 分支注入 `OPENCODE_CONFIG`，并 `Ensure` overlay
  - `buildAgent` 把 overlay 路径与模式传给 handler

- [ ] **Step 1: 写失败测试**

```go
func TestResolveAgentEndpointInjectsManagedConfig(t *testing.T) {
    t.Setenv("XDG_STATE_HOME", t.TempDir())
    t.Setenv("OPENCODE_CONFIG", "")
    cfg := &agentdconfig.Config{OpenCode: agentdconfig.OpenCodeConfig{Port: 4599}}
    ep, err := resolveAgentEndpoint(context.Background(), cfg)
    if err != nil { t.Fatal(err) }
    if !ep.ManagedConfig { t.Fatal("overlay was not injected") }
    if !containsEnv(ep.Env, "OPENCODE_CONFIG="+wantPath) { t.Fatalf("env = %v", ep.Env) }
    if _, err := os.Stat(wantPath); err != nil { t.Fatal("overlay not created") }
}

func TestResolveAgentEndpointRespectsUserConfig(t *testing.T) {
    t.Setenv("XDG_STATE_HOME", t.TempDir())
    t.Setenv("OPENCODE_CONFIG", "/user/opencode.json")
    // 断言 ep.ManagedConfig == false 且 ENV 不含 lework overlay 路径
}
```

- [ ] **Step 2: 运行并确认失败**

Run: `go test ./backend/cmd/lework -run TestResolveAgentEndpoint.*Config -v`
Expected: FAIL（`ManagedConfig` 未定义 / overlay 未创建）。

- [ ] **Step 3: 实现**

在 `resolveAgentEndpoint` 的 spawn 分支、`envSlice` 之前：
```go
managed := false
if env["OPENCODE_CONFIG"] == "" && os.Getenv("OPENCODE_CONFIG") == "" {
    if path, err := servicefile.ManagedConfigPath(); err == nil {
        if err := modelconfig.New(path).Ensure(); err == nil {
            env["OPENCODE_CONFIG"] = path
            managed = true
        } else { logs.Warnf("lework-agent: prepare opencode overlay: %s", redact(err)) }
    }
}
```
attach 分支保持 `ManagedConfig: false`。`buildAgent` 取 `servicefile.ManagedConfigPath()`，把 `handler.WithModelConfig(path, endpoint.ManagedConfig, endpoint.Attach)` 传给 `handler.New`。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/cmd/lework -run TestResolveAgentEndpoint -v && go test ./backend/cmd/lework -run TestOpenCodeEnv -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/cmd/lework
git commit -m "feat(agent): 启动 OpenCode 时注入模型配置 overlay"
```

---

### Task 8: 前端 API 客户端

**Files:**
- Modify: `frontend/packages/api/src/types.ts`
- Modify: `frontend/packages/api/src/client.ts`
- Test: `frontend/packages/api/src/client.test.ts`

**Interfaces:**
- Consumes: Task 6 的 HTTP 路由。
- Produces:
  - `NodeModelConfig`、`NodeModelProvider`、`NodeModelOption`、`NodeModelCredential`、`NodeModelIntegration`
  - `ApiClient.getNodeModelConfig(node)`
  - `ApiClient.setNodeDefaultModel(node, model: string | null)`
  - `ApiClient.saveNodeProvider(node, providerID, input)`
  - `ApiClient.deleteNodeProvider(node, providerID)`
  - `ApiClient.saveNodeCredential(node, providerID, key)`
  - `ApiClient.deleteNodeCredential(node, credentialID)`

- [ ] **Step 1: 写失败测试**

```ts
it("setNodeDefaultModel 支持清除默认模型", async () => {
    stubFetch(new Response(JSON.stringify(snapshot), { status: 200 }));
    await createApiClient().setNodeDefaultModel("n1", null);
    const [url, init] = fetchMock.mock.calls[0]!;
    expect(url).toBe("/api/nodes/n1/model-config/default");
    expect(init?.method).toBe("PUT");
    expect(JSON.parse(String(init?.body))).toEqual({ model: null });
});

it("deleteNodeCredential 对 credential id 编码", async () => {
    stubFetch(new Response(null, { status: 204 }));
    await createApiClient().deleteNodeCredential("n1", "cred/1");
    expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/nodes/n1/model-config/credentials/cred%2F1");
});
```

- [ ] **Step 2: 运行并确认失败**

Run: `cd frontend && pnpm --filter @lework/api test`
Expected: FAIL（方法不存在）。

- [ ] **Step 3: 实现**

在 `types.ts` 按设计 §8.1 定义接口；`client.ts` 增加接口声明与实现，`providerID`/`credentialID` 用 `encodeURIComponent`。请求体字段与后端 JSON tag 对齐。

- [ ] **Step 4: 运行测试与类型检查**

Run: `cd frontend && pnpm --filter @lework/api test && pnpm --filter @lework/api typecheck`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add frontend/packages/api
git commit -m "feat(api): 增加节点模型配置客户端"
```

---

### Task 9: 手机端纯逻辑

**Files:**
- Create: `frontend/apps/mobile/src/nodes/model.ts`
- Test: `frontend/apps/mobile/src/nodes/model.test.ts`

**Interfaces:**
- Consumes: Task 8 的 `NodeModelConfig`。
- Produces:
  - `defaultModelLabel(snapshot): string`（无默认返回「跟随全局」）
  - `modelOptions(snapshot): { key: string; label: string; selected: boolean }[]`
  - `providerBadges(provider): string[]`
  - `snapshotNotice(snapshot): string | null`（离线/未运行/overlay 未接管/外部配置）
  - `canEditConfig(snapshot): boolean`
  - `validateProviderForm(input): string | null`
  - `validateKey(key): string | null`

- [ ] **Step 1: 写失败测试**

覆盖：`snapshotNotice` 对 `running=false && attachOnly=false` 返回启动提示；`attachOnly=true` 返回重启 agent 提示；`overlayActive=false && managedConfig=false` 返回外部配置提示；正常返回 null。`validateProviderForm` 对空字段、非法 ID、非 http(s) URL、空模型 ID 返回不同文案，合法返回 null。`modelOptions` 按 `providerID` 分组排序并标记当前默认。

```ts
it("overlay 未接管且可自启时给出重启提示", () => {
    const notice = snapshotNotice({ ...base, service: { running: true, mode: "managed", overlayActive: false, managedConfig: true, attachOnly: false } });
    expect(notice).toContain("重启 OpenCode");
});
```

- [ ] **Step 2: 运行并确认失败**

Run: `cd frontend/apps/mobile && pnpm test`
Expected: FAIL（模块不存在）。

- [ ] **Step 3: 实现**

纯函数，无 React 依赖。文案与设计 §7.2 一致。

- [ ] **Step 4: 运行测试**

Run: `cd frontend/apps/mobile && pnpm test`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add frontend/apps/mobile/src/nodes/model.ts frontend/apps/mobile/src/nodes/model.test.ts
git commit -m "feat(mobile): 增加节点模型配置纯逻辑"
```

---

### Task 10: 手机端页面

**Files:**
- Create: `frontend/apps/mobile/app/node/[id]/index.tsx`
- Create: `frontend/apps/mobile/app/node/[id]/model.tsx`
- Modify: `frontend/apps/mobile/app/nodes.tsx`
- Modify: `frontend/apps/mobile/app/_layout.tsx`

**Interfaces:**
- Consumes: Task 8 API、Task 9 纯逻辑、`SettingsPage/SettingsSection/SettingsMenuRow`、`OptionSheet`、`useAppShell`、`useScreenTitle`。
- Produces: 用户可见入口与表单。

- [ ] **Step 1: 先做页面骨架与入口**

`nodes.tsx` 的 `NodeCard` 增加「设置 ›」按钮（`router.push(\`/node/${node.id}\`)`）。`app/node/[id]/index.tsx`：用 `useLocalSearchParams` 取 id，`useAppShell().projects.nodes` 找节点；`useScreenTitle(node?.name ?? "电脑设置")`；`SettingsPage` 内一行 `SettingsMenuRow label="模型与 Provider" value="管理"` 跳到 `/node/${id}/model`。`_layout.tsx` 注册 `node/[id]/index` 与 `node/[id]/model` 两个 `Stack.Screen`（标题「电脑设置」「模型与 Provider」）。

- [ ] **Step 2: 模型页加载与状态**

`model.tsx`：`useEffect` 调 `getNodeModelConfig`；`loading` 用现有 `LoadingScreen`；错误显示重试；`snapshotNotice` 非空时显示提示与对应按钮（`opencode.start` / `opencode.restart`，后者需 `Alert` 确认会中断会话）。`canEditConfig=false` 时隐藏或禁用写操作。

- [ ] **Step 3: 默认模型**

`SettingsSection title="默认模型"`：当前值 `defaultModelLabel`；点击打开 `OptionSheet`，items 来自 `modelOptions(snapshot)`，另加「跟随全局」项（当前有默认时）。选中后调 `setNodeDefaultModel`，用返回的 snapshot 替换状态；失败 `Alert`。

- [ ] **Step 4: Provider 列表与密钥**

`SettingsSection title="Provider"`：每行显示名称 + `providerBadges`。内置 Provider 显示「设置密钥 / 更换密钥 / 移除密钥」；`managed` 的自定义 Provider 额外显示「编辑」「删除」。编辑复用自定义 Provider 表单并预填当前值，提交仍走 `saveNodeProvider`。密钥用 `Modal` + `TextInput secureTextEntry`，保存成功清空并关闭；删除需 `Alert` 确认。删除 Provider 需确认，提示会删除该 Provider 的凭据，并在默认模型指向它时一并清除默认模型。

- [ ] **Step 5: 添加 Provider**

`SettingsSection title="添加 Provider"`：两个按钮。
- 「接入官方 Provider」：`OptionSheet` 列出 `snapshot.integrations`，选中后打开密钥表单（`saveNodeCredential`）。
- 「自定义 OpenAI 兼容」：`Modal` 表单 `ID/显示名/baseURL/模型 ID/模型显示名/API key`，提交前 `validateProviderForm`，调 `saveNodeProvider`（一次请求带 key）。

- [ ] **Step 6: 类型检查与测试**

Run: `cd frontend && pnpm -r typecheck && pnpm -r test`
Expected: PASS

- [ ] **Step 7: 提交**

```bash
git add frontend/apps/mobile/app frontend/apps/mobile/src
git commit -m "feat(mobile): 增加电脑模型与 Provider 设置页"
```

---

### Task 11: 全量验证

**Files:** 无新增。

- [ ] **Step 1: Go 检查**

```bash
gofmt -s -w .
go vet ./...
go build ./...
go test -p 1 ./...
```

Expected: 全部通过，`gofmt -l .` 为空。

- [ ] **Step 2: 前端检查**

```bash
cd frontend && pnpm install --frozen-lockfile --ignore-scripts && pnpm -r typecheck && pnpm -r test
```

Expected: 全部通过。

- [ ] **Step 3: 手工冒烟（可选，需要真实 OpenCode）**

启动一个带 `XDG_STATE_HOME` 临时目录的 agent，确认 `opencode-managed.json` 被创建且 `GET /api/nodes/{id}/model-config` 返回 `overlayActive:true`。

- [ ] **Step 4: 确认工作区**

Run: `git status --short`
Expected: 只有本计划改动的文件；不得包含 `bundles/`、`.env`、`webui/dist/` 等被忽略文件，也不要把无关的未跟踪目录（如 `deployments/devcj/`）加入提交。
