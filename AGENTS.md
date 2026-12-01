# AGENTS.md

面向在本仓库工作的 AI agent 的紧凑指南。以可执行代码/配置为准；若本文与代码冲突，以代码为准。

> 模块路径 `github.com/insmtx/lework`，Go 1.25.0（见 `go.mod`）。
>
> 产品定位：**个人用户、单用户多节点的 OpenCode 控制面**。**移动端是一等公民**：主要操作要能在 `frontend/apps/mobile` 完成，网页控制面是补充入口，不是唯一入口。企业级只描述工程质量与私有化能力，不是当前功能承诺。旧企业版/项目制产品线已在 2026-12 移除，历史见 git 与 `CHANGELOG.md`；不要据此推断当前实现。

## 常用命令

均在仓库根目录执行。

构建与运行：
- `make build` — 先构建 `frontend/apps/control-plane` 并复制到 `backend/internal/controlplane/webui/dist/`，再生成 `bundles/lework`；需要 pnpm/Node。
- `go build -o ./bundles/lework ./backend/cmd/lework/` — 只构建后端（含 `lework serve` 与 `lework agent`）。不会构建前端静态资源。
- `make frontend-control-plane` — 只构建控制面界面（别名 `control-plane-ui`）。
- `./bundles/lework` — 不带子命令时在同一进程内启动控制面与节点 agent；裸执行不再打印帮助，帮助入口是 `lework -h`。控制面需要 PostgreSQL 与启用 JetStream 的 NATS，可用 `--nats-url` / `--database-url` 或 `--config` 里的顶层 `nats:` / `database:` 段提供，缺一个都会拒绝启动。
- `./bundles/lework serve token` — 打印当前生效的注册令牌，文件缺失时生成到 `~/.config/Lework/enrollment.token`。
- 裸执行接受的根命令 flag：`--listen`、`--nats-url`、`--database-url`、`--enrollment-token`、`--token-file`、`--request-timeout`、`--heartbeat-timeout`、`--agent-config`、`--node-name`、`--workspace-root`（可重复）。
- `./bundles/lework serve --listen 127.0.0.1:8787 --nats-url nats://127.0.0.1:4222 --database-url postgres://lework@127.0.0.1:5432/lework` — 启动控制面，默认只绑定回环；两个集群依赖同样可由 `--config` 的顶层 `nats:` / `database:` 段提供。
- `./bundles/lework agent --config /etc/lework/agent.yaml` — 启动节点 agent；缺省配置路径按平台解析（见 `backend/cmd/lework/agent.go`）。
- `./bundles/lework opencode [directory]` — 连接本机 agent 管理的 OpenCode service 启动 TUI（`opencode --server <url>`）；要求 `lework agent` 已运行且为同一 OS 用户。端点发布在 `$XDG_STATE_HOME/lework/opencode-service.json`（未设置时 `~/.local/state/lework/opencode-service.json`），权限 0600。
- `./bundles/lework codex [directory]` — 同上，连接 agent 管理的 Codex app-server。
- `make run` / `make run-detached` / `make stop` / `make logs` — 操作本地依赖栈 `deployments/env/docker-compose.yml`（只有 PostgreSQL 与 NATS，业务进程自己起）。

测试：
- `go test ./...` — 默认测试，会排除 `//go:build integration` 文件。
- `go test -p 1 ./...` — CI 实际执行的命令，串行运行以避免共享资源竞争；本地出现偶发失败时优先用它复现。
- `go test ./backend/internal/<pkg>` — 单包；`go test -run ^TestName$ ./...` — 单个测试。
- `go test -tags integration ./...` — 需要 PostgreSQL 与启用 JetStream 的 NATS，用 `LEWORK_TEST_DATABASE_URL`、`LEWORK_TEST_NATS_URL` 指定；`backend/internal/agentd/integration_test.go` 还需要本机 `opencode`（`LEWORK_OPENCODE_BIN`、`LEWORK_OPENCODE_TEST_DIR`），缺少配置时用例自动 skip。
- 控制面多实例验收：设置 `LEWORK_TEST_DATABASE_URL` 与 `LEWORK_TEST_NATS_URL` 后运行 `go test -tags integration ./backend/internal/controlplane -run 'TestCrossInstance|TestPushNotificationOnlyOnce|TestOfflineAfterOwnerCrash' -count=1`。
- 不存在 `make test` / `make test-cover`。

提交前检查（顺序与 CI 一致）：
1. `gofmt -s -w .`（CI 用 `gofmt -l .` 检查，必须为空）。
2. `go vet ./...`。
3. `go build ./...`。
4. `go test -p 1 ./...`。
5. 前端改动：`cd frontend && pnpm install --frozen-lockfile --ignore-scripts && pnpm -r typecheck && pnpm -r test && pnpm --filter @lework/control-plane build`（CI 使用 Node 22、pnpm 10.28.2）。
6. `golint ./...` / `staticcheck ./...`（若已安装）。

## 分层与边界（违反后返工成本最高）

| 层 | 路径 | 可以做 | 不可以做 |
|---|---|---|---|
| 进程入口 | `backend/cmd/lework/` | cobra 命令、`lifecycle.Std().WaitExit()` / `.AddCloseFunc()` / `.Exit()`、信号处理、启动失败的 `log.Fatal` | 业务逻辑 |
| 控制面 | `backend/internal/controlplane/**` | 节点注册表、事件中心、浏览器 API、agent 网关、PostgreSQL 节点索引、UI 偏好 | 业务执行、复制 OpenCode 会话状态、组织/RBAC |
| 节点 agent | `backend/internal/agentd/**` | 注册、心跳、OpenCode/Codex 监管、PTY、WSS 传输 | 业务状态、直接持有 UI 状态 |
| 基础设施 | `backend/internal/infra/**` | NATS/JetStream 收发与测试桩（`mq`、`mq/mqtest`） | 业务规则 |
| 库代码 | `backend/internal/**` | 业务逻辑；通过返回 `error` 暴露失败 | `os.Exit()`、`lifecycle.Std()`、`log.Fatal`、`panic`、信号、cobra 依赖 |
| 共享类型 | `backend/config/`、`backend/pkg/messaging/` | 配置结构、跨进程协议类型 | 业务逻辑、外部依赖 |

实操要点：
- 控制面是唯一主线：`controlplane` 只持有节点索引、事件路由与 UI 偏好；Session / 消息 / diff / 权限 / 文件以 OpenCode 为准，**不得复制成第二状态机**。
- 节点无入站端口：`agentd` 主动出站 WSS；控制面不得直接连 OpenCode，也不要求 SSH。
- `internal/**` 不知道自己在哪个进程里运行；进程生命周期属于 `cmd/`。`lifecycle` 是第三方包 `github.com/ygpkg/yg-go/lifecycle`，不在 `backend/` 下。
- 跨层共享常量/类型下沉到最低共享包（`backend/pkg/messaging/`、`backend/pkg/lework/`），避免重复定义。进程间事件与命令类型都在 `backend/pkg/messaging/`。

## 硬性规则

- **不要随手停止或重启用户已经启动的服务。** 端口上的 dev server（`expo start`、`next dev`）、PostgreSQL/NATS、`make run` 起的容器、`lework serve`/`lework agent` 都算。需要验证时另起实例换端口（如 `--port 8083`），用完只清理自己起的那个；确实必须重启原进程时先问用户，不要直接 `kill`。
- **库代码与业务代码禁止 `panic`。** 用 `error` 向上传递。只有 `cmd/lework` 可对不可恢复的启动失败使用 `log.Fatal`。（测试桩为实现接口而 `panic` 可以接受。）
- **业务数据禁止用 `map[string]interface{}`** 跨函数签名、接口或层边界传递——定义 struct 或具体类型 map（如 `map[string]string`）。
- **禁止提交被 gitignore 的文件。** 提交前先 `git status`；`bundles/`、`.env`、`docs/superpowers`、`.superpowers/`、`.opencode`、`.agents/`、日志、前端 `out/`/`.next/`、`webui/dist/`（除 `.gitkeep`）等均被忽略。误暂存要撤回。
- **控制面 DB Schema 变更必须同步迁移逻辑。** 修改 `backend/internal/controlplane/store/` 中的 GORM 模型（增/删/改名/改约束）时：
  - 新增列/表 → GORM AutoMigrate 自动处理，无需额外操作。
  - 删除表 → 在 `migrate.go` 的 `legacyControlPlaneTables` 中登记表名。
  - 删除或重建索引 → 参考 `legacyNodeNameIndex` 的处理，在 `migrateControlPlane` 里显式 `DropIndex`。
  - GORM AutoMigrate **不会删除或重命名列/索引**，必须手动处理。

## 各目录实际职责（结构已演进，README/旧文档可能落后）

- `backend/cmd/lework/` — cobra 入口：`root.go`/`register.go`/`all.go`（裸执行组合模式）、`serve.go`（控制面）、`agent.go` / `agent_run*.go`（节点 agent）、`opencode.go`、`codex.go`、`terminal.go`、`fileconfig.go`。
- `backend/internal/controlplane/` — `node`（注册表）、`event`（事件中心）、`api`（浏览器 API）、`agentgw`（agent 网关）、`push`（审批推送）、`store`（PostgreSQL 索引与迁移）、`webui`（内嵌界面）、`authn`/`authz`、`accounts`、`schedule`、`config`。
- `backend/internal/agentd/` — 节点守护：`protocol`、`opencode`（HTTP/SSE 客户端，**不是** ACP）、`codex`、`supervisor`、`engine`、`handler`、`runner`、`transport`（WSS）、`pair`、`credential`、`servicefile`、`config`。
- `backend/internal/infra/mq/` — NATS 发布/订阅与 JetStream；`mqtest` 是控制面测试用的总线桩，**不要删**。
- `backend/pkg/messaging/` — 进程间协议：命令、事件信封、主题名与共享传输类型。
- `backend/pkg/lework/` — 路径/家目录等跨进程约定。
- `backend/config/` — 统一 `lework.yaml` 共用的 `nats:` 与 `database:` 两段。
- `frontend/apps/mobile/` — 移动端（Expo + React Native），**一等公民**：新功能默认先保证手机可用；只做网页入口、把手机当通知端视为未完成。
- `frontend/apps/control-plane/` — 浏览器界面（Next.js + pnpm workspace），构建产物内嵌进 `webui/dist`。
- `frontend/packages/` — 共享前端包：`api`、`app-ui`、`control-ui`、`store`、`ui`、`design-tokens`、`styles`、`tool-view`、`biome`、`tsconfig`。`control-ui` 依赖 `app-ui` 与 `store`，改共享组件先看它们的测试。

## 实现新功能（严格按顺序）

1. **先找参考实现。** 本项目大量复用既有模式，跳过这步是最主要的返工原因。
   - 新 cobra 命令 → 对照 `backend/cmd/lework/` 中同类文件（如 `serve.go`、`agent.go`）。
   - 新 HTTP API → `backend/internal/controlplane/api/`；路由接线在同一目录。
   - 新 agent 侧能力 → `backend/internal/agentd/handler/` 与 `backend/internal/agentd/protocol/`。
   - 新 HTTP 客户端 → grep `http.Client` / `http.NewRequest`。
   - 事件发布/订阅 → grep `infra/mq` 的 `Publish` / `Subscribe`，主题在 `pkg/messaging/subject.go`。
   - 数据库操作 → `backend/internal/controlplane/store/`。
   - 跨包常量/类型 → 先查 `backend/pkg/messaging/` 与 `backend/config/`，避免重复定义。
2. **复制现有骨架**（import 分组、函数签名、错误处理），再替换业务逻辑。
3. **“简单改动”也不能跳过第 1 步**——文件名会误导（例如 `agentd/handler` 里是协议处理器，不是 HTTP handler）。

## Go 代码风格

- import 分三组、空行分隔：标准库 → 第三方 → `github.com/insmtx/lework/...`。只在避免冲突时用别名（如 `controlplaneconfig "github.com/insmtx/lework/backend/internal/controlplane/config"`）。
- 使用 Tab，不用空格；提交前跑 `gofmt -s`；单行 <120 字符。
- 导出符号写英文 GoDoc，解释**为什么**而不是**做什么**；注释与 commit message 用中文。
- 错误显式处理并用 `fmt.Errorf("...: %w", err)` 包装；依赖注入优先于全局变量；传递 `context.Context`。

## 提交与分支

- 约定式提交：`type(scope): subject`，type 用 `feat`、`fix`、`docs`、`style`、`refactor`、`test`、`chore`。commit message 用中文。
- 分支前缀：`feat/`、`fix/`、`docs/`、`refactor/`、`test/`、`enhancement/`。
- Fork-and-PR 流程（见 `CONTRIBUTING.md`）；动手前先与上游同步，不要直接推 main。

## 文档

- `docs/README.md` — 文档索引与规范，遇到不熟悉的任务先看这里。
- 当前主线：`docs/product/{overview,roadmap,current-limitations}.md`、`docs/architecture/{overview,as-built,agent-runtime}.md`、`docs/operations/control-plane.md`。
- `docs/operations/project-structure.md` 是目前最准确的结构索引；`CHANGELOG.md` 记录历史。
- `docs/design/2026-11-01-i0-findings.md` — I0 技术验证结论。
