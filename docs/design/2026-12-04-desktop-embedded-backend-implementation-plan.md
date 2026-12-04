# 桌面端内置控制面与 agent 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让桌面安装包自带 `lework` sidecar，以显式 `--local` 方式在同一进程启动控制面（SQLite + 进程内总线）与节点 agent，同时保留远程控制面模式。

**Architecture:** 后端新增 `controlplane.Config.Local`，`openControlPlane` 在本地模式用 `store.Open` + `mq.NewMemory`，集群路径不变；桌面主进程负责按 `desktop-config.json.backend` 决定是否拉起固定端口 `127.0.0.1:47831` 的 sidecar，并用现有 `127.0.0.1:47830` 本地渲染源反代 `/api`。

**Tech Stack:** Go 1.25、GORM + glebarez/sqlite、Electron 39 + React、Vitest、pnpm。

**Spec:** `docs/design/2026-12-04-desktop-embedded-backend-design.md`

> 计划落点：仓库把实施计划放在 `docs/design/`（如 `2026-11-30-project-schedules-implementation-plan.md`），`docs/superpowers/` 被 gitignore，因此本计划也放这里。

## Global Constraints

- 后端模块路径 `github.com/insmtx/lework`，Go 1.25；库代码禁止 `panic`/`os.Exit`/`log.Fatal`。
- 集群模式行为完全不变：缺 NATS/PostgreSQL 仍然启动失败，不得静默降级到本地模式。
- 本地模式只监听回环；令牌与节点凭证不进日志、不进错误文本。
- 桌面数据只放 Electron `userData`：`desktop.yaml`、`controlplane.db`、`enrollment.token`、`node.credential`、`sidecar.pid`、`lework-sidecar.log`；不读全局 `lework.yaml` / `agent.yaml` / `node.credential`。
- 固定端口：控制面 sidecar `127.0.0.1:47831`，本地渲染源保持 `47830`。
- 只复用 `sidecar.pid` 指向的进程；绝不按 `/healthz` 认领任意控制面。
- macOS 本轮不产出 sidecar：打包脚本跳过，界面隐藏本机入口。
- 前端使用 Tab 缩进、Biome；Go 用 `gofmt -s`、import 三组。
- 每个任务一个中文约定式提交（`feat(scope): ...` / `test(scope): ...`）。
- 构建产物 `frontend/apps/desktop/build-bin/` 必须被 gitignore。

## Review Focus

- **切换模式时的进程与端口**：切到远程必须停掉 sidecar 并释放 47831；切回本机必须按需拉起。测试放在 Task 8。
- **陈旧 PID 文件**：PID 存活但健康检查失败要结束重拉；PID 缺失但 47831 有人应答要报“端口被占用”，不能认领别人的实例。测试放在 Task 8。
- **配置隔离**：全局 `agent.yaml` 不能覆盖 `desktop.yaml` 的 agent 段。测试放在 Task 4。
- **SQLite 并发**：文件库必须带 `busy_timeout(5000)` 与 `journal_mode(WAL)`，内存库保持原样。测试放在 Task 2。
- **OpenCode 缺失**：首次启动要给出可操作提示且仍能进入界面。探测逻辑测试放在 Task 7；弹窗与继续/退出流程放在 Task 9 手工验收。

---

## File Structure

后端：

- Create `backend/internal/infra/mq/memory.go` — 生产可用的进程内总线 `MemoryBus` / `NewMemory`。
- Modify `backend/internal/infra/mq/mqtest/bus.go` — 改为 `mq.MemoryBus` 的薄别名。
- Move `backend/internal/infra/mq/mqtest/bus_test.go` → `backend/internal/infra/mq/memory_test.go`。
- Modify `backend/internal/controlplane/store/store.go` — 文件库 DSN 增加 WAL / busy_timeout。
- Create `backend/internal/controlplane/store/store_dsn_test.go`。
- Modify `backend/internal/controlplane/config/config.go` — 新增 `Local bool`。
- Modify `backend/cmd/lework/serve.go` — `openControlPlane` 本地分支。
- Create `backend/cmd/lework/serve_local_test.go`。
- Modify `backend/cmd/lework/root.go`、`backend/cmd/lework/serve.go` — `--local` / `--db` flag。
- Modify `backend/cmd/lework/all_config.go`、`backend/cmd/lework/agent_run.go` — 本地模式默认工作目录改为主目录。
- Modify `backend/cmd/lework/all_config_test.go`、`backend/cmd/lework/serve_test.go`、`backend/cmd/lework/root_test.go`（如需）。

桌面：

- Modify `frontend/apps/desktop/src/shared/desktop-config.ts` — `backend` 字段、IPC 通道、bridge 方法。
- Modify `frontend/apps/desktop/src/main/desktop-config.ts` — 读写 `backend`、`migrateBackendMode`、`resolveBackendMode`。
- Modify `frontend/apps/desktop/src/preload/index.ts` — 暴露本机后端 bridge。
- Create `frontend/apps/desktop/src/main/local-backend.ts` — 二进制解析、参数/YAML、进程生命周期、OpenCode 探测。
- Create `frontend/apps/desktop/src/main/upstreams.ts` — `resolveUpstreams` 纯函数。
- Modify `frontend/apps/desktop/src/main/index.ts` — 启动/切换/退出接线与 IPC。
- Create `frontend/apps/desktop/src/main/__tests__/local-backend.test.ts`。
- Create `frontend/apps/desktop/src/main/__tests__/upstreams.test.ts`。
- Modify `frontend/apps/desktop/src/main/__tests__/desktop-config.test.ts`。
- Modify `frontend/packages/control-ui/src/components/control-server-address-dialog.tsx` + `.test.tsx`。

打包：

- Modify `frontend/apps/desktop/electron-builder.yml`、`frontend/apps/desktop/package.json`、`.gitignore`、`.github/workflows/release.yml`。
- Create `frontend/apps/desktop/scripts/prepare-local-backend.mjs`。
- Create `frontend/apps/desktop/src/main/__tests__/prepare-local-backend.test.ts`。
- Modify `frontend/apps/desktop/src/main/__tests__/electron-builder-config.test.ts`。

---

### Task 1: 生产可用的进程内总线

**Files:**
- Move: `backend/internal/infra/mq/mqtest/bus_test.go` → `backend/internal/infra/mq/memory_test.go`
- Create: `backend/internal/infra/mq/memory.go`
- Modify: `backend/internal/infra/mq/mqtest/bus.go`

**Interfaces:**
- Produces: `func mq.NewMemory() *mq.MemoryBus`; `*mq.MemoryBus` 实现 `EventBus`、`EventSubscriber`、`CorePublisher`、`CoreSubscriber`、`CoreRequesterBytes`、`PullSubscriber` 与 `Close() error`。
- Keeps: `func mqtest.New() *mqtest.Bus`，其中 `type Bus = mq.MemoryBus`。

- [ ] **Step 1: 把总线测试迁到 mq 包并让它先失败**

执行 `git mv backend/internal/infra/mq/mqtest/bus_test.go backend/internal/infra/mq/memory_test.go`，把文件首行改成 `package mq`，把 `New()` 改成 `NewMemory()`，把 `mq.ErrNoResponders` 改成 `ErrNoResponders`，删除 `mq` import。运行 `go test ./backend/internal/infra/mq`，预期编译失败：`undefined: MemoryBus`。

- [ ] **Step 2: 写 `memory.go` 的完整实现**

把 `mqtest/bus.go` 的类型与逻辑搬过来：`Bus` → `MemoryBus`，`New` → `NewMemory`，错误前缀 `mqtest:` → `mq:`。保留按 subject 通配、按 `(stream, durable)` 分组的轮转、`RequestBytes` 的队列组选择。

- [ ] **Step 3: 补 `PublishCore` 与 `Close`**

```go
// PublishCore 同步投递给匹配的 Core 订阅者；没有订阅者时直接丢弃（与 Core NATS 一致）。
func (b *MemoryBus) PublishCore(ctx context.Context, subject string, data []byte) error
// Close 幂等；内存总线没有需要刷盘的资源。
func (b *MemoryBus) Close() error
```

`PublishCore` 按 queue 组每组只调用一个 handler，返回值丢弃；handler 错误返回给调用方。

- [ ] **Step 4: 新增 `PublishCore` / `Close` 测试**

在 `memory_test.go` 增加：

```go
func TestPublishCoreDeliversToOneSubscriberPerQueueGroup(t *testing.T)
func TestPublishCoreDropsWhenNoSubscriber(t *testing.T)
func TestCloseIsIdempotent(t *testing.T)
```

第一个测试注册两个相同 queue 的 `SubscribeCore`，等待 `subscriberCounts` 的 core 计数到 2，发布后断言只有一个 handler 被调用；第二个断言 `PublishCore` 返回 nil；第三个连续 `Close()` 两次都返回 nil。

- [ ] **Step 5: 把 mqtest 改成薄别名**

`mqtest/bus.go` 只保留：

```go
package mqtest

import "github.com/insmtx/lework/backend/internal/infra/mq"

type Bus = mq.MemoryBus

func New() *Bus { return mq.NewMemory() }
```

运行 `go test ./backend/internal/infra/mq/... ./backend/internal/controlplane/...`，预期全部通过（包括 `push/notifier_test.go` 里的 `*mqtest.Bus`）。

- [ ] **Step 6: 提交**

```bash
git add backend/internal/infra/mq
git commit -m "feat(mq): 新增生产可用的进程内事件总线"
```

---

### Task 2: SQLite 文件库并发设置

**Files:**
- Modify: `backend/internal/controlplane/store/store.go:317-327`
- Create: `backend/internal/controlplane/store/store_dsn_test.go`

**Interfaces:**
- Keeps: `func sqliteDSN(path string) (string, error)` 签名不变。

- [ ] **Step 1: 写失败测试**

```go
func TestSQLiteFileDSNUsesConcurrencyPragmas(t *testing.T) {
	dsn, err := sqliteDSN(filepath.Join(t.TempDir(), "controlplane.db"))
	if err != nil { t.Fatal(err) }
	if !strings.Contains(dsn, "_pragma=busy_timeout(5000)") { t.Fatalf("dsn = %q", dsn) }
	if !strings.Contains(dsn, "_pragma=journal_mode(WAL)") { t.Fatalf("dsn = %q", dsn) }
}

func TestSQLiteMemoryDSNStaysInMemory(t *testing.T) {
	dsn, err := sqliteDSN(":memory:")
	if err != nil { t.Fatal(err) }
	if strings.Contains(dsn, "busy_timeout") || strings.Contains(dsn, "journal_mode") {
		t.Fatalf("memory dsn should not set file pragmas: %q", dsn)
	}
	if !strings.Contains(dsn, "mode=memory") || !strings.Contains(dsn, "cache=shared") {
		t.Fatalf("memory dsn = %q", dsn)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/controlplane/store -run 'TestSQLite(File|Memory)DSN' -v`
Expected: FAIL，文件库 DSN 不含 pragma。

- [ ] **Step 3: 修改 `sqliteDSN`**

文件库分支返回 `path` 后追加 `_pragma=busy_timeout(5000)` 与 `_pragma=journal_mode(WAL)`；已有 `?` 时用 `&` 连接。内存分支保持现状。

- [ ] **Step 4: 运行通过**

Run: `go test ./backend/internal/controlplane/store -run 'TestSQLite(File|Memory)DSN' -v`
Expected: PASS。

- [ ] **Step 5: 提交**

```bash
git add backend/internal/controlplane/store
git commit -m "feat(store): SQLite 文件库启用 WAL 与 busy_timeout"
```

---

### Task 3: 控制面本地模式配置与装配

**Files:**
- Modify: `backend/internal/controlplane/config/config.go:52-79`
- Modify: `backend/cmd/lework/serve.go:190-242`
- Create: `backend/cmd/lework/serve_local_test.go`

**Interfaces:**
- Produces: `controlplane.Config.Local bool`；`openControlPlane(cfg)` 在 `cfg.Local` 时用 SQLite + `mq.NewMemory()`，并返回同样的 `*controlPlaneRuntime`。
- Consumes: Task 1 的 `mq.NewMemory`；Task 2 的 `store.Open` 行为。

- [ ] **Step 1: 写本地装配测试**

```go
func TestOpenControlPlaneLocalServesHealthz(t *testing.T) {
	cfg := controlplaneconfig.Default()
	cfg.Local = true
	cfg.EnrollmentToken = "local-test-token-123"
	cfg.ListenAddr = "127.0.0.1:0"
	cfg.DBPath = filepath.Join(t.TempDir(), "controlplane.db")

	rt, err := openControlPlane(cfg)
	if err != nil { t.Fatalf("openControlPlane: %v", err) }
	t.Cleanup(func() { _ = rt.Close() })

	rec := httptest.NewRecorder()
	rt.srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK { t.Fatalf("healthz = %d", rec.Code) }
}

func TestOpenControlPlaneLocalRequiresDBPath(t *testing.T) {
	cfg := controlplaneconfig.Default()
	cfg.Local = true
	cfg.EnrollmentToken = "local-test-token-123"
	cfg.DBPath = ""
	if _, err := openControlPlane(cfg); err == nil || !strings.Contains(err.Error(), "db path") {
		t.Fatalf("err = %v, want a db path error", err)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/cmd/lework -run 'TestOpenControlPlaneLocal' -v`
Expected: FAIL（`Local` 字段不存在或仍强制集群配置）。

- [ ] **Step 3: 加 `Local` 字段**

在 `Config` 中加：

```go
// Local 表示单机模式：SQLite + 进程内总线，不连接 NATS/PostgreSQL。
Local bool
```

同时把 `DBPath` 的注释改成“本地模式使用 SQLite 文件；集群模式忽略”。

- [ ] **Step 4: 改写 `openControlPlane`**

保持 `Validate()` 首先执行；本地分支跳过 `ValidateCluster()` 与 NATS/Database 非空检查：

```go
if cfg.Local {
	if strings.TrimSpace(cfg.DBPath) == "" {
		return nil, errors.New("control plane db path is required in local mode")
	}
	st, err = store.Open(cfg.DBPath)
	// bus = mq.NewMemory(); deps 五个字段都指向它
	logs.Infof("control plane: local mode: SQLite + in-process bus")
} else {
	// 现有 ValidateCluster + nil 检查 + OpenPostgres + NewNATS
}
```

失败时的回滚顺序保持“先 store、后 bus、最后 controlplane”。错误信息不拼接 URL。

- [ ] **Step 5: 运行测试**

Run: `go test ./backend/cmd/lework -run 'TestOpenControlPlaneLocal' -v`
Expected: PASS。
再跑 `go test ./backend/internal/controlplane/... ./backend/cmd/lework` 确认集群路径未回归。

- [ ] **Step 6: 提交**

```bash
git add backend/internal/controlplane/config backend/cmd/lework/serve.go backend/cmd/lework/serve_local_test.go
git commit -m "feat(controlplane): 支持 SQLite 与进程内总线的本地模式"
```

---

### Task 4: 本地模式默认工作目录改为主目录

**Files:**
- Modify: `backend/cmd/lework/all_config.go:44-74`
- Modify: `backend/cmd/lework/agent_run.go:486`
- Modify: `backend/cmd/lework/all_config_test.go`

**Interfaces:**
- Produces: `func defaultWorkspaceRoot(useHome bool) (string, error)` 与 `func applyDefaultWorkspaceRoots(cfg *agentdconfig.Config, useHome bool) error`。
- `resolveAgentConfig` 从 `serveCfg.Local` 取得 `useHome`；独立 `lework agent` 永远传 `false`。

- [ ] **Step 1: 写本地默认目录测试**

```go
func TestResolveAgentConfigLocalDefaultsToHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	defaultAgentConfigPath = func() string { return filepath.Join(t.TempDir(), "absent-agent.yaml") }
	t.Cleanup(func() { defaultAgentConfigPath = defaultConfigPath })
	hostname = func() (string, error) { return "box", nil }
	t.Cleanup(func() { hostname = os.Hostname })

	cfg, err := resolveAgentConfig(
		controlplaneconfig.Config{Local: true, ListenAddr: "127.0.0.1:47831", EnrollmentToken: "tok-value-1234567"},
		agentOverrides{},
	)
	if err != nil { t.Fatalf("resolveAgentConfig: %v", err) }
	if len(cfg.WorkspaceRoots) != 1 || cfg.WorkspaceRoots[0] != home {
		t.Fatalf("roots = %v, want [%s]", cfg.WorkspaceRoots, home)
	}
}
```

再加一个子测试：`Local: true` 且 `agentOverrides{workspaceRoots: []string{explicit}}` 时结果仍是 `explicit`，并且目录没有被创建。

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/cmd/lework -run 'TestResolveAgentConfigLocalDefaultsToHome' -v`
Expected: FAIL（仍是 `/opt/lework/...`）。

- [ ] **Step 3: 改签名与实现**

`defaultWorkspaceRoot(useHome bool)`：`useHome` 时返回 `os.UserHomeDir()`，否则保持 `/opt/lework/<user>/workspace`。`applyDefaultWorkspaceRoots(cfg, useHome)` 只在非 home 分支 `MkdirAll`；home 已存在，不创建。

`resolveAgentConfig` 的调用改成 `applyDefaultWorkspaceRoots(cfg, serveCfg.Local)`；`agent_run.go` 改成 `applyDefaultWorkspaceRoots(cfg, false)`。同步修改现有测试里的三处调用。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/cmd/lework -run 'TestResolveAgentConfig|TestApplyDefaultWorkspaceRoots' -v`
Expected: PASS，现有 `/opt` 断言不变。

- [ ] **Step 5: 加配置隔离测试**

```go
func TestResolveAgentConfigUnifiedBaseWinsOverGlobalAgentYAML(t *testing.T) {
	dir := t.TempDir()
	global := filepath.Join(dir, "agent.yaml")
	os.WriteFile(global, []byte("node_name: global-node\n"), 0o600)
	defaultAgentConfigPath = func() string { return global }
	t.Cleanup(func() { defaultAgentConfigPath = defaultConfigPath })

	base := agentdconfig.Default()
	base.NodeName = "desktop-node"
	base.WorkspaceRoots = []string{"/home/u"}

	cfg, err := resolveAgentConfig(
		controlplaneconfig.Config{Local: true, ListenAddr: "127.0.0.1:47831", EnrollmentToken: "tok-value-1234567"},
		agentOverrides{base: &base},
	)
	if err != nil { t.Fatalf("resolveAgentConfig: %v", err) }
	if cfg.NodeName != "desktop-node" { t.Fatalf("node = %q", cfg.NodeName) }
}
```

- [ ] **Step 6: 运行并提交**

Run: `go test ./backend/cmd/lework`
Expected: PASS。

```bash
git add backend/cmd/lework
git commit -m "feat(agent): 本地模式默认使用用户主目录作为工作目录"
```

---

### Task 5: `--local` 与 `--db` 启动参数

**Files:**
- Modify: `backend/cmd/lework/root.go:84-109`
- Modify: `backend/cmd/lework/serve.go:88-106`
- Modify: `backend/cmd/lework/serve_test.go`

**Interfaces:**
- 裸 `lework` 的 `--local` 写入 `opts.serve.Local`，`--db` 写入 `opts.serve.DBPath`。
- `lework serve` 的 `--local` 写入 `cfg.Local`，`--db` 写入 `cfg.DBPath`。
- 默认值 `cfg.DBPath = controlplaneconfig.DefaultDBPath()`。

- [ ] **Step 1: 写 flag 测试**

```go
func TestLocalBackendFlagsOnRootAndServe(t *testing.T) {
	commands := map[string]*cobra.Command{"root": newRootCommand(), "serve": newServeCommand()}
	for label, cmd := range commands {
		local := cmd.Flags().Lookup("local")
		if local == nil || local.DefValue != "false" { t.Fatalf("%s: --local missing or wrong default", label) }
		db := cmd.Flags().Lookup("db")
		if db == nil || db.DefValue != controlplaneconfig.DefaultDBPath() {
			t.Fatalf("%s: --db default = %v", label, db)
		}
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/cmd/lework -run TestLocalBackendFlagsOnRootAndServe -v`
Expected: FAIL（flag 不存在）。

- [ ] **Step 3: 加 flag 与帮助文本**

在 root 与 serve 的 flag 集合中加：

```go
flags.BoolVar(&cfg.Local, "local", false, "run control plane with SQLite and an in-process bus (no NATS/PostgreSQL)")
flags.StringVar(&cfg.DBPath, "db", controlplaneconfig.DefaultDBPath(), "SQLite database path for --local")
```

serve 的长帮助补一句 `--local` 不要求 NATS/PostgreSQL；集群模式说明保持。

- [ ] **Step 4: 运行测试并提交**

Run: `go test ./backend/cmd/lework`
Expected: PASS。

```bash
git add backend/cmd/lework
git commit -m "feat(cli): 新增 --local 与 --db 参数"
```

---

### Task 6: 桌面配置的后端模式与 bridge 通道

**Files:**
- Modify: `frontend/apps/desktop/src/shared/desktop-config.ts`
- Modify: `frontend/apps/desktop/src/main/desktop-config.ts`
- Modify: `frontend/apps/desktop/src/preload/index.ts`
- Modify: `frontend/apps/desktop/src/main/__tests__/desktop-config.test.ts`

**Interfaces:**
- Produces in `shared/desktop-config.ts`：
  - `DesktopConfig.backend?: "local" | "remote"`
  - `desktopLocalBackendAvailableChannel = "lework-desktop:local-backend-available"`
  - `desktopUseLocalBackendChannel = "lework-desktop:use-local-backend"`
  - `DesktopConfigApi` 增加 `isLocalBackendAvailable(): Promise<boolean>` 与 `useLocalBackend(): Promise<void>`。
- Produces in `main/desktop-config.ts`：
  - `resolveBackendMode(config, localAvailable): "local" | "remote"`
  - `migrateBackendMode(config, localAvailable, hasRemoteOverride = false): Partial<DesktopConfig> | null`

- [ ] **Step 1: 写失败测试**

在 `desktop-config.test.ts` 增加：

```ts
it("reads and persists the backend mode", () => {
	const dir = mkdtempSync(join(tmpdir(), "lework-desktop-"));
	writeDesktopConfig(dir, { backend: "local" });
	expect(readDesktopConfig(dir)).toEqual({ backend: "local" });
});

it("migrates legacy remote addresses to remote", () => {
	expect(migrateBackendMode({ apiBaseURL: "https://x/v1" }, true)).toEqual({ backend: "remote" });
	expect(migrateBackendMode({ controlPlaneBaseURL: "https://x" }, false)).toEqual({ backend: "remote" });
	expect(migrateBackendMode({ backend: "local" }, true)).toBeNull();
});

it("defaults a fresh install to local only when the sidecar exists", () => {
	expect(migrateBackendMode({}, true)).toEqual({ backend: "local" });
	expect(migrateBackendMode({}, false)).toEqual({ backend: "remote" });
	expect(migrateBackendMode({}, true, true)).toEqual({ backend: "remote" });
});

it("falls back to remote when local mode is configured but unavailable", () => {
	expect(resolveBackendMode({ backend: "local" }, false)).toBe("remote");
	expect(resolveBackendMode({ backend: "local" }, true)).toBe("local");
	expect(resolveBackendMode({ backend: "remote" }, true)).toBe("remote");
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && pnpm --filter @lework/desktop test -- src/main/__tests__/desktop-config.test.ts`
Expected: FAIL（`migrateBackendMode` 未导出）。

- [ ] **Step 3: 实现 shared 与 main 配置**

`readDesktopConfig` 只接受 `"local" | "remote"`；`writeDesktopConfig` 的 patch 自然带上 `backend`。`migrateBackendMode` 规则：已有 `backend` 返回 `null`；有任一远程地址或 `hasRemoteOverride`（`LEWORK_CONTROL_PLANE_URL` 非空）返回 `remote`；否则按 `localAvailable` 返回。`resolveBackendMode` 即“显式 local 但 binary 不存在时退回 remote”。

- [ ] **Step 4: preload 暴露 bridge**

```ts
isLocalBackendAvailable: () => ipcRenderer.invoke(desktopLocalBackendAvailableChannel),
useLocalBackend: () => ipcRenderer.invoke(desktopUseLocalBackendChannel),
```

- [ ] **Step 5: 运行测试与 typecheck 并提交**

Run: `cd frontend && pnpm --filter @lework/desktop test -- src/main/__tests__/desktop-config.test.ts && pnpm --filter @lework/desktop typecheck`
Expected: PASS。

```bash
git add frontend/apps/desktop/src/shared/desktop-config.ts frontend/apps/desktop/src/main/desktop-config.ts frontend/apps/desktop/src/preload/index.ts frontend/apps/desktop/src/main/__tests__/desktop-config.test.ts
git commit -m "feat(desktop): 增加本机/远程后端模式配置"
```

---

### Task 7: sidecar 参数、desktop.yaml 与 OpenCode 探测

**Files:**
- Create: `frontend/apps/desktop/src/main/local-backend.ts`
- Create: `frontend/apps/desktop/src/main/__tests__/local-backend.test.ts`

**Interfaces:**
- Produces:
  - `LOCAL_BACKEND_PORT = 47831`
  - `buildLocalBackendArgs({ configPath, dbPath }): string[]` → `["--local","--config",configPath,"--db",dbPath]`
  - `buildDesktopConfigYAML(input: { listen; tokenFile; controlPlaneURL; credentialFile; nodeName; workspaceRoots }): string`
  - `ensureDesktopConfigFile(userDataDir, opts: { hostname; homeDir }): void`（已存在不覆盖）
  - `resolveLocalBackendBinary({ isPackaged, resourcesPath, platform, env }): string | null`
  - `localBackendBinary(...): string | null`（解析后再 `existsSync`）
  - `probeOpenCode(binary: string, exec?): Promise<"missing" | "ok" | "warn">`

- [ ] **Step 1: 写失败测试**

```ts
it("builds the fixed sidecar arguments", () => {
	expect(buildLocalBackendArgs({ configPath: "/u/desktop.yaml", dbPath: "/u/controlplane.db" })).toEqual([
		"--local", "--config", "/u/desktop.yaml", "--db", "/u/controlplane.db",
	]);
});

it("writes an isolated desktop.yaml and never overwrites it", () => {
	const dir = mkdtempSync(join(tmpdir(), "lework-desktop-"));
	ensureDesktopConfigFile(dir, { hostname: "box", homeDir: "/home/u" });
	const text = readFileSync(join(dir, "desktop.yaml"), "utf8");
	expect(text).toContain("listen: \"127.0.0.1:47831\"");
	expect(text).toContain("ws://127.0.0.1:47831/api/agent/connect");
	expect(text).toContain("node.credential");
	expect(text).toContain("node_name: \"box\"");
	expect(text).toContain("- \"/home/u\"");

	ensureDesktopConfigFile(dir, { hostname: "other", homeDir: "/other" });
	expect(readFileSync(join(dir, "desktop.yaml"), "utf8")).toBe(text);
});

it("resolves the packaged sidecar and the dev override", () => {
	expect(resolveLocalBackendBinary({ isPackaged: true, resourcesPath: "/r", platform: "win32", env: {} }))
		.toBe(join("/r", "bin", "lework.exe"));
	expect(resolveLocalBackendBinary({ isPackaged: false, resourcesPath: "/r", platform: "linux", env: {} }))
		.toBeNull();
	expect(resolveLocalBackendBinary({ isPackaged: false, resourcesPath: "/r", platform: "linux", env: { LEWORK_LOCAL_BINARY: "/tmp/lework" } }))
		.toBe("/tmp/lework");
});

it("classifies opencode probe results", async () => {
	expect(await probeOpenCode("opencode", async () => undefined)).toBe("ok");
	expect(await probeOpenCode("opencode", async () => { throw Object.assign(new Error("x"), { code: "ENOENT" }); })).toBe("missing");
	expect(await probeOpenCode("opencode", async () => { throw new Error("boom"); })).toBe("warn");
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && pnpm --filter @lework/desktop test -- src/main/__tests__/local-backend.test.ts`
Expected: FAIL（模块不存在）。

- [ ] **Step 3: 实现纯函数**

YAML 用 JSON 字符串双引号包每个值（合法 YAML，能安全表示 Windows 路径）。`ensureDesktopConfigFile` 用 `writeFileSync(path, content, { flag: "wx", mode: 0o600 })` 并吞掉 `EEXIST`。`probeOpenCode` 默认用 `execFile(binary, ["--version"], { timeout: 2000, windowsHide: true })`。

> `shortcut:` 预检固定探测 `LEWORK_OPENCODE_BINARY` 或 `opencode`；手工改 desktop.yaml 里的 `agent.opencode.binary` 只影响 sidecar 启动，等设置项落地后再让预检读文件。

- [ ] **Step 4: 运行测试并提交**

Run: `cd frontend && pnpm --filter @lework/desktop test -- src/main/__tests__/local-backend.test.ts`
Expected: PASS。

```bash
git add frontend/apps/desktop/src/main/local-backend.ts frontend/apps/desktop/src/main/__tests__/local-backend.test.ts
git commit -m "feat(desktop): 生成本机后端配置与启动参数"
```

---

### Task 8: sidecar 进程生命周期

**Files:**
- Modify: `frontend/apps/desktop/src/main/local-backend.ts`
- Modify: `frontend/apps/desktop/src/main/__tests__/local-backend.test.ts`

**Interfaces:**
- Produces:
  - `startLocalBackend(options): Promise<LocalBackend>`，`LocalBackend = { baseURL: string; stop(): Promise<void> }`
  - `options` 注入测试 seam：`spawnProcess`、`isAlive`、`probeHealth`、`killTree`、`sleep`、`healthTimeoutMs`、`pollIntervalMs`。
  - 生产默认值：`spawn`、`process.kill(pid,0)`、`fetch(baseURL + "/healthz")`、Windows `taskkill /PID /T /F`、其他 `SIGTERM` 等 5s 后 `SIGKILL`。

- [ ] **Step 1: 写失败测试**

```ts
it("reuses a healthy sidecar recorded in sidecar.pid", async () => {
	// 预写 sidecar.pid=123，isAlive=true，probeHealth=true
	// 断言返回 baseURL 且 spawnProcess 未被调用
});

it("kills an unhealthy recorded sidecar and spawns again", async () => {
	// isAlive=true，第一次 probeHealth=false；断言 killTree(123) 被调用、spawnProcess 被调用
});

it("refuses to adopt a healthy backend without a pid file", async () => {
	// sidecar.pid 不存在，probeHealth=true；断言 rejects /端口.*占用/
});

it("fails with the log path when the spawned sidecar never becomes healthy", async () => {
	// spawnProcess 返回 { pid: 456 }，probeHealth 恒 false；断言错误包含 lework-sidecar.log
});

it("stop is idempotent", async () => {
	// 调两次 stop，断言 killTree 只调用一次
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && pnpm --filter @lework/desktop test -- src/main/__tests__/local-backend.test.ts`
Expected: FAIL（`startLocalBackend` 不存在）。

- [ ] **Step 3: 实现 `startLocalBackend`**

顺序：

1. `ensureDesktopConfigFile(userDataDir, { hostname: os.hostname(), homeDir: os.homedir() })`。
2. 读 `sidecar.pid`；PID 存活：
   - `probeHealth` 成功 → 直接返回 `{ baseURL, stop }`（复用）。
   - 失败 → `killTree(pid)`、清 PID 文件，继续拉起。
3. 没有可用 PID 但 `probeHealth` 成功 → `throw new Error("端口 47831 已被其他进程占用")`。
4. `spawn(binary, buildLocalBackendArgs(...), { windowsHide: true, stdio: ["ignore", logFd, logFd] })`，写 `sidecar.pid`，关闭父进程的 log fd。
5. 轮询 `/healthz`（默认 10s、200ms 间隔）；超时则 `killTree` 并抛错，错误里带 `lework-sidecar.log` 路径。
6. `stop` 闭包内用 `stopped` 标记保证幂等。

- [ ] **Step 4: 运行测试并提交**

Run: `cd frontend && pnpm --filter @lework/desktop test -- src/main/__tests__/local-backend.test.ts`
Expected: PASS。

```bash
git add frontend/apps/desktop/src/main/local-backend.ts frontend/apps/desktop/src/main/__tests__/local-backend.test.ts
git commit -m "feat(desktop): 管理 sidecar 的复用、拉起与退出"
```

---

### Task 9: 主进程上游解析与启动接线

**Files:**
- Create: `frontend/apps/desktop/src/main/upstreams.ts`
- Create: `frontend/apps/desktop/src/main/__tests__/upstreams.test.ts`
- Modify: `frontend/apps/desktop/src/main/index.ts`

**Interfaces:**
- Produces: `resolveUpstreams(config, localBackendURL: string | null, env?): { apiBaseURL: string; controlPlaneBaseURL: string }`。
- `index.ts` 使用 Task 6 的模式函数、Task 8 的 `startLocalBackend`、Task 7 的 `localBackendBinary` / `probeOpenCode`。

- [ ] **Step 1: 写失败测试**

```ts
it("uses the local backend URL and ignores LEWORK_CONTROL_PLANE_URL in local mode", () => {
	expect(resolveUpstreams({ backend: "local" }, "http://127.0.0.1:47831", {
		LEWORK_CONTROL_PLANE_URL: "https://remote.example.com",
	})).toMatchObject({ controlPlaneBaseURL: "http://127.0.0.1:47831" });
});

it("lets LEWORK_CONTROL_PLANE_URL override the saved remote address", () => {
	expect(resolveUpstreams({ backend: "remote", controlPlaneBaseURL: "https://saved.example.com" }, null, {
		LEWORK_CONTROL_PLANE_URL: "https://env.example.com",
	})).toMatchObject({ controlPlaneBaseURL: "https://env.example.com" });
});

it("keeps the legacy /v1 upstream fallback", () => {
	expect(resolveUpstreams({ backend: "remote" }, null, {}).apiBaseURL).toBe("http://localhost:8080/v1");
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && pnpm --filter @lework/desktop test -- src/main/__tests__/upstreams.test.ts`
Expected: FAIL（模块不存在）。

- [ ] **Step 3: 实现 `upstreams.ts` 并删掉 index.ts 里的旧实现**

本地模式 `controlPlaneBaseURL = localBackendURL`，不读 `LEWORK_CONTROL_PLANE_URL`；远程模式保持环境变量 > 保存地址 > 默认 `http://127.0.0.1:8787`。`apiBaseURL` 逻辑保持现状。

- [ ] **Step 4: 接线 `index.ts`**

关键顺序：

1. `whenReady`：迁移 `controlPlaneBaseURL` → 计算 `localAvailable`（`!is.dev` 且 `localBackendBinary(...) !== null`；`pnpm dev` 默认不启动 sidecar，继续用 Vite 代理）→ `migrateBackendMode(config, localAvailable, Boolean(process.env.LEWORK_CONTROL_PLANE_URL))` → `resolveBackendMode`。
2. `!is.dev && mode === "local"` 时 `ensureLocalBackendStarted()`：探测 OpenCode；`missing` 时 `dialog.showMessageBox` 提供「继续 / 退出」；`warn` 只 `console.warn`。开发模式不自动拉起 sidecar（与设计 §7.1 一致），需要时手工启动并把 `LEWORK_CONTROL_PLANE_URL` 指过去。
3. 启动失败：写日志 + `dialog.showErrorBox`，继续用本地地址创建 `localOrigin`，让连接门禁提供改地址入口。
4. `startLocalOrigin` 使用 `resolveUpstreams(config, localBackend?.baseURL ?? null)`；现有所有调用点（`desktopGetServerAddress`、清空地址的分支、`migrateFromFileOrigin`）都补上 `localBackend?.baseURL ?? null`。
5. `migrateFromFileOrigin` 命中旧 localStorage 地址时，同时写 `{ apiBaseURL, controlPlaneBaseURL, backend: "remote" }` 并停掉刚启动的 sidecar，避免“配置是 local、上游却被迁移成 remote”。
6. IPC `desktopLocalBackendAvailableChannel` 返回重新计算的 binary 可用性；`desktopUseLocalBackendChannel` 先确保 sidecar 启动，再写 `{ backend: "local" }` 并 `localOrigin.setUpstreams`，失败时不写配置。
7. `desktopSetApiBaseURLChannel` 写远程地址时同时写 `{ backend: "remote" }`（否则下次启动仍按 local 解析、刚保存的地址被忽略），写完 `await shutdownLocalBackend()`。
8. `quitApp` 与 `before-quit` 都先 `shutdownLocalBackend()` 再 `shutdownLocalOrigin()`。

- [ ] **Step 5: 运行测试与 typecheck 并提交**

Run: `cd frontend && pnpm --filter @lework/desktop test -- src/main/__tests__/upstreams.test.ts && pnpm --filter @lework/desktop typecheck`
Expected: PASS。

```bash
git add frontend/apps/desktop/src/main/upstreams.ts frontend/apps/desktop/src/main/__tests__/upstreams.test.ts frontend/apps/desktop/src/main/index.ts
git commit -m "feat(desktop): 启动并切换本机内置后端"
```

---

### Task 10: 连接地址弹窗的“使用本机服务”

**Files:**
- Modify: `frontend/packages/control-ui/src/components/control-server-address-dialog.tsx`
- Modify: `frontend/packages/control-ui/src/components/control-server-address-dialog.test.tsx`

**Interfaces:**
- Consumes: `window.leworkDesktop.isLocalBackendAvailable?()` 与 `window.leworkDesktop.useLocalBackend?()`。
- 不传 bridge 时行为与现在完全一致。

- [ ] **Step 1: 写失败测试**

```tsx
it("shows the local backend button only when the bridge reports availability", async () => {
	(window as Window & { leworkDesktop?: unknown }).leworkDesktop = {
		isLocalBackendAvailable: async () => true,
		useLocalBackend: vi.fn(),
	};
	await openDialog(vi.fn());
	expect(document.body.textContent).toContain("使用本机内置服务");

	delete (window as Window & { leworkDesktop?: unknown }).leworkDesktop;
	await openDialog(vi.fn());
	expect(document.body.textContent).not.toContain("使用本机内置服务");
});

it("uses the local backend, closes the dialog and reloads", async () => {
	const useLocalBackend = vi.fn().mockResolvedValue(undefined);
	(window as Window & { leworkDesktop?: unknown }).leworkDesktop = {
		isLocalBackendAvailable: async () => true,
		useLocalBackend,
	};
	const onOpenChange = vi.fn();
	await openDialog(onOpenChange);

	const button = [...document.querySelectorAll("button")].find((item) =>
		item.textContent?.includes("使用本机内置服务"),
	);
	await act(async () => { button?.click(); });

	expect(useLocalBackend).toHaveBeenCalledTimes(1);
	expect(onOpenChange).toHaveBeenCalledWith(false);
	expect(reload).toHaveBeenCalledTimes(1);
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && pnpm --filter @lework/control-ui test -- src/components/control-server-address-dialog.test.tsx`
Expected: FAIL（按钮不存在）。

- [ ] **Step 3: 实现按钮**

打开弹窗时异步查询可用性；可用时在 `DialogFooter` 左侧渲染 `variant="ghost"` 按钮「使用本机内置服务」。点击：

```ts
setBusy(true);
try {
  await bridge.useLocalBackend?.();
  onOpenChange(false);
  if (onSaved) onSaved(); else window.location.reload();
} catch (caught) {
  setError(caught instanceof Error ? caught.message : "无法启动本机服务");
} finally { setBusy(false); }
```

切换失败要显示错误并保持弹窗打开；不要写 localStorage。

- [ ] **Step 4: 运行测试并提交**

Run: `cd frontend && pnpm --filter @lework/control-ui test -- src/components/control-server-address-dialog.test.tsx`
Expected: PASS。

```bash
git add frontend/packages/control-ui/src/components/control-server-address-dialog.*
git commit -m "feat(control-ui): 支持一键切换到本机内置服务"
```

---

### Task 11: 打包与发布流程

**Files:**
- Create: `frontend/apps/desktop/scripts/prepare-local-backend.mjs`
- Create: `frontend/apps/desktop/src/main/__tests__/prepare-local-backend.test.ts`
- Modify: `frontend/apps/desktop/electron-builder.yml`
- Modify: `frontend/apps/desktop/package.json`
- Modify: `frontend/apps/desktop/src/main/__tests__/electron-builder-config.test.ts`
- Modify: `.gitignore`
- Modify: `.github/workflows/release.yml`

**Interfaces:**
- Produces: `resolveLocalBackendTarget(args): { goos: "windows" | "linux"; goarch: "amd64" | "arm64"; ext: "" | ".exe" } | null`（从脚本导出，供测试）。
- `electron-builder.yml` 的 `extraResources` 增加 `from: build-bin` / `to: bin`。

- [ ] **Step 1: 写脚本解析测试**

```ts
import { resolveLocalBackendTarget } from "../../../scripts/prepare-local-backend.mjs";

it("maps desktop targets to Go build targets", () => {
	expect(resolveLocalBackendTarget(["--win", "--x64"])).toEqual({ goos: "windows", goarch: "amd64", ext: ".exe" });
	expect(resolveLocalBackendTarget(["--linux", "--arm64"])).toEqual({ goos: "linux", goarch: "arm64", ext: "" });
	expect(resolveLocalBackendTarget(["--mac", "--arm64"])).toBeNull();
});
```

- [ ] **Step 2: 实现脚本**

脚本从 `frontend/apps/desktop/scripts` 上溯四级找仓库根；`mkdirSync("build-bin")`；用 `spawn("go", ["build","-trimpath","-o", out, "./backend/cmd/lework/"], { cwd: repoRoot, env: {...process.env, CGO_ENABLED:"0", GOOS, GOARCH}, stdio:"inherit", shell: process.platform === "win32" })`。Linux 产物 `chmodSync(out, 0o755)`。只有被直接执行时才运行：比较 `import.meta.url` 与 `pathToFileURL(process.argv[1]).href`。

- [ ] **Step 3: 接打包配置**

`electron-builder.yml`：

```yaml
extraResources:
  - from: build-bin
    to: bin
  # 现有两个 PDF 条目保留
```

`package.json` 增加 `"prepare:local-backend": "node scripts/prepare-local-backend.mjs"`，并把下面三个脚本改成先调用它：

```json
"dist:win:x64": "pnpm run prepare:local-backend -- --win --x64 && pnpm run icons && pnpm run compile && electron-builder --win --x64 --publish never",
"dist:linux:x64": "pnpm run prepare:local-backend -- --linux --x64 && ...",
"dist:linux:arm64": "pnpm run prepare:local-backend -- --linux --arm64 && ..."
```

macOS 与 `dist:dir` 保持不变（无 sidecar）。

- [ ] **Step 4: gitignore 与 CI**

`.gitignore` 加 `frontend/apps/desktop/build-bin/`。

`.github/workflows/release.yml` 的 desktop job 在构建前加：

```yaml
- name: Setup Go
  if: startsWith(matrix.name, 'win-') || startsWith(matrix.name, 'linux-')
  uses: actions/setup-go@v5
  with:
    go-version-file: go.mod
```

- [ ] **Step 5: 补 electron-builder 断言并运行**

在 `electron-builder-config.test.ts` 增加：配置包含 `from:\s*build-bin` 与 `to:\s*bin`。

Run: `cd frontend && pnpm --filter @lework/desktop test -- src/main/__tests__/prepare-local-backend.test.ts src/main/__tests__/electron-builder-config.test.ts`
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
git add frontend/apps/desktop/scripts/prepare-local-backend.mjs frontend/apps/desktop/package.json frontend/apps/desktop/electron-builder.yml frontend/apps/desktop/src/main/__tests__/prepare-local-backend.test.ts frontend/apps/desktop/src/main/__tests__/electron-builder-config.test.ts .gitignore .github/workflows/release.yml
git commit -m "feat(release): 桌面安装包内置 lework sidecar"
```

---

## 最终验证

后端：

```bash
gofmt -s -w .
go vet ./...
go build ./...
go test -p 1 ./...
```

前端：

```bash
cd frontend
pnpm install --frozen-lockfile --ignore-scripts
pnpm -r typecheck
pnpm -r test
pnpm --filter @lework/control-plane build
```

手工验收（Windows + Linux）：

- 全新安装、无服务地址 → 直接进入界面，能看到本机节点。
- 打开 Session / 终端 / 文件 / 计划任务。
- 退出后 `lework` 与 `opencode` 进程树干净；再次启动能复用或重新拉起。
- 改成远程地址可正常连接；切回本机可用，且 47831 已被释放/重新监听。
- 卸载或改名 OpenCode 后启动，界面给出明确提示而不是静默空白。
- macOS 包（若产出）只显示远程地址流程，不出现本机入口。

## 已知不在本轮范围

- macOS sidecar 打包与公证。
- 手机通过局域网连桌面端。
- 在 UI 里编辑 `workspace_roots` 或 OpenCode 路径。
- 进程内总线的历史回放；状态收敛依赖 10s `node.snapshot`。
