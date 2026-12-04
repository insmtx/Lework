# 桌面端内置控制面与 agent 设计

> 日期：2026-12-04 ｜ 状态：待批准 ｜ 范围：桌面端（Windows / Linux）、裸 `lework` 本地模式
>
> 相关文档：`docs/design/2026-11-14-controlplane-nats-pg-design.md`、`docs/superpowers/specs/2026-11-11-lework-combined-startup-design.md`、`docs/operations/control-plane.md`

## 1. 意图与目标

桌面端目前只是控制面的客户端：用户必须另外准备一个控制面（NATS + PostgreSQL），
再在“修改服务地址”里填它的地址。目标是让桌面安装包自带后端：

1. 安装后直接可用：桌面启动时拉起本机控制面 + 节点 agent，不需要另起 server，
   不需要 NATS / PostgreSQL。
2. 本机就是节点：agent 管理本机 OpenCode，浏览器/桌面界面通过回环 HTTP 访问控制面。
3. 保留远程能力：现有“连接远程控制面”的部署方式不变，用户可以随时切回。
4. 复用同一条后端代码路径：sidecar 就是 `lework` 二进制本身，不新写一套服务。

这会推翻 `2026-11-14` 设计里“生产不保留 SQLite / 进程内总线”的反目标，但只对
显式的本地模式生效；集群模式仍要求 NATS + PostgreSQL，行为不变。

## 2. 非目标 / 反目标

本次不做：

- macOS 本地模式与打包（用户明确先不考虑）；
- 手机通过局域网连桌面端（后续把监听改成非回环即可，本次保持回环）；
- 安装、升级、定位 OpenCode 二进制（OpenCode 仍由用户自行安装，agent 只负责启动它）；
- 在 Electron/Node 里重写控制面；
- 把 OpenCode 的 session/message 状态复制进本地库；
- 无 NATS/PG 的多实例部署。

反目标：

- 配置了 NATS/PG 却静默降级到本地模式；
- 桌面端只支持本机、删掉远程服务地址；
- 本地模式把账号、鉴权、项目索引、计划任务砍掉。

## 3. 约束

- `frontend/apps/desktop` 是 Electron + React，现有本地渲染源监听
  `127.0.0.1:47830`，把 `/api` 反代到 `controlPlaneBaseURL`，`/v1` 反代到旧后端。
- 桌面主进程已有单实例锁、托盘、自动更新；本地后端必须跟这些生命周期协同。
- `lework` 裸执行已经同时启动控制面与 agent，但 `openControlPlane` 现在强制
  `ValidateCluster()` 并只走 `store.OpenPostgres` + `mq.NewNATS`。
- `store.Open`（SQLite）已存在；`mqtest.Bus` 是内存总线，但明确标注“仅测试”，
  且 `PublishCore` 未实现，不能直接用于 PTY / 实时增量。
- 仓库规则：`internal/**` 不处理进程生命周期；进程装配只在 `backend/cmd/lework/`。
- 发布流程在 `.github/workflows/release.yml` 的 `desktop` job，三平台各自原生构建；
  本次只给 win-x64 / linux-x64 准备 sidecar。
- `build-bin/` 属于构建产物，必须进 `.gitignore`，不能提交。

## 4. 方案选择

| 方案 | 做法 | 取舍 |
|---|---|---|
| A. sidecar 单进程（选定） | 安装包内置 `lework` 二进制，桌面启动时拉起裸 `lework --local`（SQLite + 进程内总线），控制面与 agent 同进程 | 复用全部后端能力；需要 Go 本地模式、子进程生命周期、平台打包 |
| B. 两个 sidecar | 分别拉起 `serve --local` 与 `agent` | 没有收益，多一份生命周期与配置，放弃 |
| C. Electron 内重写 | 在 Node 里实现注册、鉴权、存储、调度，直连 OpenCode | 重复实现、丢多节点与推送、工作量最大，放弃 |

## 5. 运行形态

```text
Electron main
  ├─ 启动本地后端（backend=local 时）
  │    lework --local --listen 127.0.0.1:47831
  │           --db <userData>/controlplane.db
  │           --token-file <userData>/enrollment.token
  │    └─ 同进程：controlplane（SQLite + 内存总线）+ agent（拉起 opencode）
  ├─ 本地渲染源 127.0.0.1:47830
  │    ├─ 静态 renderer
  │    └─ /api → 127.0.0.1:47831
  └─ BrowserWindow → http://127.0.0.1:47830
```

- 控制面只监听回环；本机请求按现有 `LocalAdmin` 规则直接是管理员，不需要登录。
- agent 通过 `ws://127.0.0.1:47831/api/agent/connect` 注册，令牌来自同一个
  `enrollment.token`，由组合启动自动派生，不写日志。
- 桌面端自己的界面仍然只走 `/api`；控制面内嵌 WebUI 不参与桌面流程。
- 手机/浏览器以后要连这台 PC 时，只需把监听改成非回环并走现有账号登录，
  本次不改。

### 5.1 启动与退出

1. `app.whenReady` 时先读 `desktop-config.json` 决定 `backend: local | remote`
   （缺省见 §9 迁移）。
2. local 且 sidecar 存在：启动 sidecar → 轮询 `/healthz`（上限 10s）→ 启动本地渲染源
   → 建窗口。
3. sidecar 不存在（macOS 或未打包）：禁用本机模式，退回远程地址流程。
4. sidecar 启动失败：把子进程输出写到 `<userData>/lework-sidecar.log`，弹错误框并
   打开窗口；连接门禁仍允许用户改成远程地址。
5. 退出：先 `SIGTERM` 等 5s；Windows 用 `taskkill /PID <pid> /T /F`，Linux 用
   `SIGKILL` 兜底。sidecar 自身退出时会关闭存储、agent 与 OpenCode 子进程。

### 5.2 端口、身份与数据

- sidecar 固定监听 `127.0.0.1:47831`（与本地渲染源 47830 相邻）。
- 主进程在 `<userData>/sidecar.pid` 记录自己拉起的 PID，启动时按顺序判断：
  - PID 文件指向的进程仍存活且 `/healthz` 返回 ok：视为上次残留的 sidecar，直接复用；
  - PID 存活但 `/healthz` 失败：结束该进程后重新拉起；
  - PID 不存在或已退出：端口空闲则拉起；端口被别的进程占用则弹错误框，
    提示关闭占用进程（与本地渲染源 47830 的处理一致）。
- 只复用自己 PID 文件对应的进程：不按 `/healthz` 认领任意控制面，避免同一台机器上
  另一个 OS 用户或另一份数据库被当成本机实例。
- 数据全部放 Electron `userData`：
  - `controlplane.db`（SQLite）
  - `enrollment.token`（0600）
  - `desktop.yaml`（桌面专用配置，见 §5.3）
  - `node.credential`（agent 0600，路径在 `desktop.yaml` 里显式指定）
  - `lework-sidecar.log`
  - `sidecar.pid`
- 不改 `XDG_*` / `APPDATA`，避免影响 OpenCode 自己的状态目录。

### 5.3 配置隔离

桌面端不跟随用户全局的 `lework.yaml` / `agent.yaml` / `node.credential`：这些可能
指向远程控制面或旧节点身份。桌面首次运行在 `<userData>/desktop.yaml` 生成：

```yaml
controlplane:
  listen: 127.0.0.1:47831
  token_file: <userData>/enrollment.token
agent:
  control_plane_url: ws://127.0.0.1:47831/api/agent/connect
  credential_file: <userData>/node.credential
  node_name: <hostname>
  workspace_roots:
    - <用户主目录>
```

- `enrollment_token` 不写入文件，由组合启动从同一 `token_file` 派生。
- 启动命令固定带 `--config <userData>/desktop.yaml`，因此不会被默认路径的
  `lework.yaml` 覆盖。
- 数据库路径用 `--db <userData>/controlplane.db`，不依赖平台配置目录。
- 文件已存在时不覆盖，允许用户后来手工调整 workspace 等字段。

## 6. 后端本地模式

### 6.1 配置与 flag

- `controlplane.Config` 增加 `Local bool`。
- 裸 `lework` 与 `serve` 都增加：
  - `--local`：使用 SQLite + 进程内总线；
  - `--db <path>`：SQLite 文件路径，默认 `controlplane.DefaultDBPath()`。
- 本地模式仍然调用 `Validate`（令牌、监听地址、超时等），跳过 `ValidateCluster`；
  `DBPath` 为空视为配置错误。
- 本地模式且 `workspace_roots` 仍为空时，默认目录从 `/opt/lework/<user>/workspace`
  改为用户主目录（`os.UserHomeDir()`），不再尝试创建 `/opt`。集群模式保持原默认。
  桌面生成的 `desktop.yaml` 会显式写主目录，CLI 手工 `--local` 也有合理默认。
- 集群模式路径完全不变：仍要求 `--nats-url` / `--database-url`（或配置文件）。

### 6.2 装配

`openControlPlane` 按 `cfg.Local` 分支：

```go
if cfg.Local {
    st, err = store.Open(cfg.DBPath)
    bus  = mq.NewMemory()
} else {
    st, err = store.OpenPostgres(*cfg.Database)
    bus  = mq.NewNATS(cfg.NATS.URL)
}
```

其余 `bootstrap.EnsureAdmin`、`controlplane.New`、五个 `Deps` 字段、返回的
`controlPlaneRuntime` 都不变，`Close` 顺序也不变（先控制面，后总线）。

启动日志明确打印一次“local mode: SQLite + in-process bus”，不要打印令牌。

### 6.3 进程内总线

把 `mqtest.Bus` 的实现提升为生产可用的 `mq.NewMemory()`：

- 新增 `backend/internal/infra/mq/memory.go`，实现控制面用到的全部接口：
  `Publish`、`SubscribeBytes`、`SubscribePull`、`SubscribeCore`、
  `RequestBytes`、`PublishCore`。
- `PublishCore` 同步投递给匹配的 `SubscribeCore` 订阅者；没有订阅者直接丢弃
  （与 Core NATS 语义一致）。
- `Publish` 的语义与现有 mqtest 保持一致：先字节订阅者，再按
  `(stream, durable)` 分组各投递一次；handler 错误返回给发布方。
- `mqtest` 变成 `mq.NewMemory` 的薄别名（`type Bus = mq.MemoryBus`），
  现有测试只改构造点；`mqtest` 自己的总线测试迁到 `mq/memory_test.go`。
- `SubscribeBytes` 的 `startSeq` 在内存实现中忽略（没有历史回放），等价于
  `DeliverNew`；状态由每 10s 的 `node.snapshot` 收敛。这一点写进注释。

未使用的 `Request` / `Subscribe` / `SubscribeFrom` / `SubscribeManualDurable`
返回明确的“not implemented”错误，并加 `shortcut:` 注释，避免未来静默丢消息。
`MemoryBus.Close` 幂等，只关闭订阅者已取消后的残留状态，不阻塞退出。

### 6.4 SQLite 并发设置

本地模式把账号、节点、计划、偏好全部放到 SQLite，事件网关、调度器与 HTTP
请求会并发写。`store.Open` 打开文件库时补上：

- `_pragma=busy_timeout(5000)`：避免瞬时并发直接报 “database is locked”；
- `_pragma=journal_mode(WAL)`：读写不互相阻塞。

内存库（`:memory:`，测试用）保持现状。DSN 构造集中在 `sqliteDSN`，测试覆盖
文件库带 pragma、内存库不带。

## 7. 桌面端改动

### 7.1 主进程

新增 `src/main/local-backend.ts`：

- `resolveLocalBackendBinary()`：生产取
  `join(process.resourcesPath, "bin", "lework[.exe]")`；开发可被
  `LEWORK_LOCAL_BINARY` 覆盖，默认找仓库 `bundles/lework`。开发模式（`pnpm dev`）
  默认不启动 sidecar，继续用现有 Vite 代理；需要验证时显式设置
  `LEWORK_LOCAL_BINARY` 并手动把 `LEWORK_CONTROL_PLANE_URL` 指到已启动的实例。
- `startLocalBackend({ userDataDir })`：
  - 参数固定为
    `--local --config <userData>/desktop.yaml --db <userData>/controlplane.db`；
    `--listen` / `--token-file` 已写在 `desktop.yaml` 里，避免双重来源；
  - `spawn` 时 `windowsHide: true`，stdout/stderr 追加到日志；
  - 写 `sidecar.pid`，轮询 `/healthz`，超时返回带日志路径的错误；
  - 返回 `{ baseURL, stop }`。
- `stop()` 做幂等关闭，清理 PID 文件，并在 `app.before-quit` / `quitApp` 里调用。

`src/main/desktop-config.ts` 增加 `backend?: "local" | "remote"`；保留
`apiBaseURL` / `controlPlaneBaseURL` 表示远程地址。

`src/main/index.ts`：

- `resolveUpstreams` 改为接收“本地后端 URL”与配置。优先级：
  1. `backend=local` 且本地后端可用：`controlPlaneBaseURL` 用本地后端，
     `LEWORK_CONTROL_PLANE_URL` 不参与；
  2. `backend=remote`：`LEWORK_CONTROL_PLANE_URL` 覆盖存储的远程地址（现有行为）；
  3. 没有显式模式：有远程地址/环境变量时按 remote，否则按 local（见 §9）。
- `app.whenReady` 先决定模式，local 时启动 sidecar，再 `startLocalOrigin`。
- 新增 IPC：
  - `desktopLocalBackendAvailable` → boolean；
  - `desktopUseLocalBackend` → 写 `backend: "local"`，先启动 sidecar，再更新
    本地源上游；启动失败则保留原模式并返回错误。
- `desktopSetApiBaseURL` 保存远程地址时写 `backend: "remote"`，并停止 sidecar
  （释放端口、数据库与 OpenCode 子进程）；下次切回本机再按需拉起。

### 7.2 渲染层

- preload 暴露 `window.leworkDesktop.isLocalBackendAvailable()` 与
  `useLocalBackend()`。
- `ControlServerAddressDialog` 增加可选能力（不传则为现有行为）：
  显示“使用本机内置服务”按钮；点击后调用 IPC、关闭弹窗、整页 reload。
- 本地模式下连接门禁直接通过（回环管理员），不出现登录页。
- 地址不可用但本地模式可用时，门禁仍提供“使用本机服务”入口。

### 7.3 打包与 CI

- `electron-builder.yml` 增加：
  ```yaml
  extraResources:
    - from: build-bin
      to: bin
  ```
  sidecar 在 asar 之外，运行时从 `process.resourcesPath/bin` 取。
- 新增 `scripts/prepare-local-backend.mjs`：根据 `--win/--linux`、`--x64/--arm64`
  推断 `GOOS/GOARCH`，在仓库根执行
  `go build -trimpath -o build-bin/lework[.exe] ./backend/cmd/lework/`；
  Linux 产物 `chmod 0755`。macOS 目标不构建，直接跳过。
- `dist:desktop:*` 脚本在 electron-builder 之前调用该脚本；本地开发用
  `make build` 的 `bundles/lework` 或 `LEWORK_LOCAL_BINARY`。
- `.gitignore` 增加 `frontend/apps/desktop/build-bin/`。
- CI 的 desktop job 增加 `actions/setup-go`（`go-version-file: go.mod`）；
  win-x64 / linux-x64 会产出 sidecar，mac 两个目标保持现状（远程模式）。
- sidecar 二进制未签名；Windows 首次运行可能触发 SmartScreen，文档里说明。

### 7.4 OpenCode 缺失提示

桌面主进程在启动 sidecar 前做一次轻量探测：按 `desktop.yaml` 里的
`agent.opencode.binary`（默认 `opencode`）执行 `--version`，2s 超时。

- 找不到：弹对话框说明“需要先安装 OpenCode”，给出官方安装命令，并允许用户
  继续进入界面（节点会在线但会话失败）或退出。
- 找到：正常启动。
- 版本命令失败但二进制存在：只记日志，不阻塞启动。

本次不新增 agent 协议里的引擎状态字段；如果 OpenCode 在运行中消失，仍以
sidecar 日志与节点报错为准。这比在协议、API、UI 三层加状态小得多。

## 8. 测试策略

Go（先写测试）：

1. `mq/memory_test.go`：通配、durable 轮转、`PublishCore` 投递、无订阅者丢弃、
   `RequestBytes` 无应答者返回 `ErrNoResponders`、订阅取消后不再收到、`Close` 幂等。
2. `mqtest` 改为别名后现有控制面测试全部保持通过。
3. `controlplane` 本地装配：`store.Open(":memory:")` + `mq.NewMemory()` +
   `controlplane.New` + `Handler()` 上跑 `/healthz` 与一个最小 API，证明不需要 NATS/PG。
4. `cmd/lework`：`--local` 设置 `Local`、`--db` 覆盖路径、集群模式缺 NATS/PG 仍报错、
   `--local` 时 `desktop.yaml` 的 agent 段不会被默认 `agent.yaml` 覆盖。
5. `openControlPlane` 本地失败路径：空 `DBPath`、无法写 SQLite 时返回错误且不泄漏路径凭据。
6. `store`：文件库 DSN 带 `busy_timeout` 与 WAL，内存库保持原样；现有 CRUD 测试不变。
7. `resolveAgentConfig`：本地模式且未配置 roots 时默认主目录；集群模式仍是
   `/opt/lework/<user>/workspace`；显式 roots 不被覆盖。

桌面（vitest）：

1. `buildLocalBackendArgs`：local/remote、数据库与令牌路径、端口、`--config` 路径。
2. `buildDesktopConfig`：首次生成包含 loopback URL、credential_file、node_name、
   workspace_roots；已存在文件不覆盖。
3. `migrateBackendMode`：旧配置（有 apiBaseURL/controlPlaneBaseURL）→ remote；
   空配置 → local（有 binary）/ remote（无 binary）。
4. `resolveUpstreams`：local 时忽略 `LEWORK_CONTROL_PLANE_URL`；remote 时环境变量
   覆盖最后保存的地址。
5. `reuseOrSpawn`：PID 存活且 healthz ok → 复用；PID 存活但 healthz 失败 → 结束重拉；
   端口被非本实例占用 → 报错。
6. 连接地址弹窗：有本机能力时显示按钮，调用 IPC 并 reload；无能力时不显示。
7. sidecar 启停：spawn 失败、健康检查超时、切到远程时 stop、重复 stop 幂等（mock child）。
8. OpenCode 预检：找不到二进制返回可展示的错误，找到时不阻塞。

手工验收（Windows + Linux）：

- 全新安装、无服务地址 → 直接进入界面，能看到本机节点。
- 打开 Session / 终端 / 文件 / 计划任务。
- 退出后进程树干净；再次启动复用或重新拉起正常。
- 改成远程地址可正常连接；切回本机可用。
- 卸载 OpenCode 后启动，界面给出明确错误而不是静默空白。

## 9. 兼容性与迁移

- 已有安装只要 `desktop-config.json` 里存在 `apiBaseURL` 或
  `controlPlaneBaseURL`，迁移为 `backend: "remote"`，行为不变。
- 全新安装、且 sidecar 存在时默认 `backend: "local"`。
- macOS 安装包没有 sidecar：迁移结果始终是 remote，设置里不显示本机入口。
- 远程模式继续支持 SaaS 与私有化地址；`LEWORK_CONTROL_PLANE_URL` 只覆盖远程
  地址，不改变已保存的 `backend` 模式。
- 桌面本地模式只读 `<userData>/desktop.yaml`，不读全局 `lework.yaml` /
  `agent.yaml` / `node.credential`；从 CLI 切到桌面不会带过去旧节点身份。
- 数据迁移：从远程切到本机时，本地库是空的，节点重新注册；不复制远端数据。

## 10. 我做的决定（可推翻）

1. sidecar 用裸 `lework --local`，不新增 `lework desktop` 子命令。
2. 本地模式用显式 `--local`，不在缺 NATS/PG 时自动降级。
3. 桌面默认本机、远程可选；已有远程配置迁移为 remote。
4. 固定回环端口 47831；只复用 `sidecar.pid` 指向的进程，不按 `/healthz` 认领任意实例。
5. 后端数据与 agent 身份全部放 Electron `userData`，桌面生成独立的
   `desktop.yaml`，不改平台的 XDG/APPDATA。
6. 进程内总线提升 `mqtest` 实现，而不是维护第二份内存总线。
7. 本次只做 Windows/Linux；macOS 继续远程模式，UI 自动隐藏本机入口。
8. OpenCode 仍由用户安装；桌面只做启动前探测与提示，不改 agent 协议。
9. 手机局域网访问不在本次范围。
10. 切换到远程模式时停止 sidecar，切回本机再按需拉起。
11. `LEWORK_CONTROL_PLANE_URL` 只影响远程地址，不覆盖用户选择的 `backend: local`。
12. 开发模式（`pnpm dev`）不自动启动 sidecar，继续用现有 Vite 代理。
13. 本机模式默认 `workspace_roots` 为用户主目录；不做首次启动目录选择，后续再加设置项。

## 11. 风险与已知限制

- **OpenCode 依赖**：用户没装 OpenCode 时本机模式无法工作；需要清晰的错误与文档。
- **Windows 进程树**：强制结束 sidecar 时 OpenCode 子进程可能残留；用 `taskkill /T`，
  并在 sidecar 内保留现有优雅关闭路径。
- **本地 vs 集群行为差异**：内存总线没有历史回放、没有多实例；相关逻辑只能靠
  集群模式测试覆盖。本地状态的最终一致依赖 `node.snapshot`。
- **SQLite 并发**：已加 WAL 与 busy_timeout，但单文件仍是单写者；调度器与请求
  同时写时可能排队，不会像 PostgreSQL 那样横向扩展。
- **安全边界**：回环请求即管理员，本机任意进程都能控制节点，与 CLI 现状一致；
  桌面端固定端口 47830/47831，同一台机器多 OS 用户同时运行桌面端不受支持。
- **工作目录边界**：本机模式的 `workspace_roots` 决定 agent 能访问哪些目录，
  选得过宽等于把本机文件读写权限交给 agent 客户端。
- **发布体积/时间**：每个桌面包多一个 Go 二进制；desktop job 增加 Go 构建步骤。
- **macOS**：本次不产出 sidecar，必须保证 UI 降级而不是报错；后续补公证与打包。
- **自动更新**：sidecar 随整包更新；若用户停留在远程模式，不会启动 sidecar。
