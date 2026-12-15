<div align="center">

<!--
  素材说明：
  - badge（license / go / web / website）：仓库内置自包含 SVG，见 docs/images/badges/，不依赖外网。
  - logo：docs/images/logo.png（原始素材见 docs/images/logo.svg）。
-->
<img src="./docs/images/logo.png" width="120" height="120" alt="Lework" />

# Lework

**一个窗口，管好你的所有 AI 编码节点。**

开源、可自托管、企业级品质的 AI 工作平台。

> 把多台机器上的 AI 编码能力收进一个控制面，任务、审批与结果，随时随地掌握。

[![License](./docs/images/badges/license.svg)](./LICENSE)
![Go](./docs/images/badges/go.svg)
![Web](./docs/images/badges/web.svg)
[![Website](./docs/images/badges/website.svg)](https://lework.ai/)

**目录** · [为什么是 Lework](#为什么是-lework) · [它解决什么问题](#它解决什么问题) · [核心特色](#核心特色) · [今天就能用](#今天就能用) · [一分钟理解](#一分钟理解) · [系统架构](#系统架构) · [下载安装](#下载安装) · [快速开始](#快速开始) · [开发指南](#开发指南) · [相关文档](#相关文档) · [许可证](#许可证)

</div>

---

## 为什么是 Lework

写代码的机器不止一台：笔记本、工作站、服务器、DGX Spark 上各自跑着 OpenCode。机器一多，问题就来了：

- **每台机器一个终端窗口**，切换、查看、审批、恢复全靠人记；
- **项目在 A，算力在 B**，想让任务跨机执行，没有统一入口；
- **离开电脑就失控**，审批卡住、任务跑完或失败，人都不知道；
- **配置散落各处**，插件、MCP、模型、Action 藏在 JSON、CLI 和目录里；
- **状态不可对账**，断线、重启、切机后，不知道哪些 Session 还在跑。

Lework 把多台机器上的 OpenCode 收进一个控制面：浏览器和手机都能看、能批、能继续，节点不需要公网 IP，也不需要 SSH。执行和会话状态仍以 OpenCode 为准——**Lework 不造新的 Agent Runtime，只把你已有的能力管起来。**

## 它解决什么问题

| 你的痛点 | Lework 的做法 |
|---|---|
| 多台机器要开多个 TUI | 一个控制面统一查看节点、项目、Session、工具调用与审批 |
| 手机不在电脑旁就干等 | Android App 与浏览器体验一致，支持审批、文件、计划任务与推送 |
| 节点没有公网 IP / 不想开端口 | `lework agent` 主动出站 WSS 连接控制面，断线自动重连 |
| 想让远程机器干活却要配 SSH | 扫码或配对码把节点绑定到账号，凭证本机保存，节点不暴露入站端口 |
| 任务状态和 OpenCode 不同步 | 会话、消息、Diff、权限、文件都以 OpenCode 为准，不复制第二套状态 |
| 想区分临时查看和历史记录 | 跨节点项目聚合、项目定时执行、会话逻辑归档 |
| 关键操作只看不改 | 在界面里看 Diff、浏览/下载文件、直接打开 Session 级终端 |

**目标用户**：拥有 2 台以上机器（笔记本、工作站、服务器、DGX Spark）的独立开发者、个人研究者，以及已经在用 OpenCode、不想再开一堆 TUI 的重度个人用户。

- 今天可用：[当前能力边界](docs/product/current-limitations.md)
- 路线图：[I0–I5](docs/product/roadmap.md)
- 产品定位：[产品概览](docs/product/overview.md)

## 核心特色

- **移动端是一等公民**：不是网页端的缩小版。登录、审批、文件、计划任务、推送与 App 内升级都能在 Android App 完成。
- **零入站端口**：节点主动出站连接控制面，不要求 SSH，不暴露 OpenCode，也不依赖公网可达。
- **一个窗口管多机**：注册、心跳、在线状态、项目目录、Session、Diff、文件与终端集中呈现。
- **共享同一份 OpenCode**：`lework opencode` 连接 agent 管理的 OpenCode service，TUI 里创建的 Session 也能在控制面看到并操作。
- **轻量但不简陋**：单文件二进制同时包含 `lework serve` 与 `lework agent`，控制面界面已内嵌；支持 PostgreSQL 多实例与 NATS 事件扇出。
- **企业级品质，个人级形态**：工程质量与私有化可自托管是我们的标准；当前不提供组织、RBAC、多租户与计费。

## 今天就能用

| 能力 | 说明 | 状态 |
|---|---|---|
| 多节点注册与心跳 | agent 主动出站 WSS；断线重连；节点无入站端口 | 已实现 |
| 账号与节点配对 | 邮箱密码登录；二维码 / 配对码确认节点归属，凭证 0600 保存 | 已实现 |
| OpenCode / Codex 进程管理 | agent 启动并监控本机执行引擎，仅绑定回环 | 已实现 |
| 统一 Session | 按目录创建、继续、中断、重命名、删除；查看消息、工具、子会话与审批 | 已实现 |
| Diff / 文件 / 终端 | 按本轮消息读 Diff；目录内文件浏览、上传与下载；Session 级持久 PTY | 已实现 |
| 移动端 | Android App：登录、会话、审批、文件、计划任务、推送与升级 | 已实现 |
| 项目与计划任务 | 跨节点项目聚合、主节点选择、默认项目、按项目定时执行 | 已实现 |
| 会话归档 | 逻辑归档与取消归档，不改动 OpenCode 数据 | 已实现 |
| 自动跨节点调度 | 按规则自动选择执行节点 | 路线图 I2 |
| Git 任务上下文 | A 项目、B 执行、结果回 A | 路线图 I3 |
| 配置与 Action 控制面 | 插件、MCP、模型、Action 的读取、写入、回滚 | 路线图 I4 |

尚未实现的能力、已知限制与边界见 [当前能力边界](docs/product/current-limitations.md)。

## 一分钟理解

```text
控制面（浏览器 / 手机）
  ├── 节点 A：lework agent → opencode serve
  ├── 节点 B：lework agent → opencode serve
  └── 节点 C（DGX Spark）：lework agent → opencode serve

选节点 → 选项目目录 → 打开或新建 Session → 发任务
  → 实时看消息 / 工具 / 审批 → 看 Diff / 文件 / 终端
```

一个窗口管理多台机器，不必为每台机器开一个 TUI。

## 系统架构

```text
Browser (Next.js) / Mobile (Expo)   frontend/apps/{control-plane,mobile}
    │ HTTP + SSE + WebSocket
    ▼
Lework Control Plane (Go + PostgreSQL + NATS, `lework serve`)
    │ WSS outbound
    ▼
lework agent (`lework agent`) ──► opencode serve / codex app-server (127.0.0.1)
```

- **控制面**：节点注册表、事件中心、浏览器 API、agent 网关、PostgreSQL 存储与 NATS 事件扇出；
- **节点侧**：`lework agent` 负责注册、心跳、执行引擎监管、PTY 与本地代理；
- **数据真相**：Session、消息、Diff、权限、文件均以对应执行引擎（OpenCode / Codex）为准。

「企业级」描述的是工程质量、私有化与可自托管能力，不代表当前已提供服务。组织、部门、RBAC、多租户、计费、内置知识库不在当前阶段范围，也不作为现成能力宣传。旧企业版产品线已在 2026-12 移除，历史见 `CHANGELOG.md`。

详见 [架构概览](docs/architecture/overview.md) 与 [当前实现基线](docs/architecture/as-built.md)。

## 下载安装

预构建产物发布在 COS，当前稳定版为 **v0.18.4**（最新版本号以
[LATEST.txt](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/LATEST.txt) 为准）。
换版本时把链接路径里的 `0.18.4` 替换成目标版本即可。

### 移动端

COS 不提供 `.apk` 直接下载，Android 安装包以 zip 分发，解压后安装：

- [lework-android-0.18.4.zip](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/android/lework-android-0.18.4.zip)

### 服务端 / 节点二进制

单文件二进制，同时包含 `lework serve` 与 `lework agent`，控制面界面已内嵌。

| 平台 | 包 |
|---|---|
| Linux amd64 | [lework-linux_amd64-0.18.4.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/server/lework-linux_amd64-0.18.4.tar.gz) |
| Linux arm64 | [lework-linux_arm64-0.18.4.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/server/lework-linux_arm64-0.18.4.tar.gz) |
| macOS arm64 | [lework-darwin_arm64-0.18.4.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/server/lework-darwin_arm64-0.18.4.tar.gz) |
| macOS amd64 | [lework-darwin_amd64-0.18.4.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/server/lework-darwin_amd64-0.18.4.tar.gz) |
| Windows amd64 | [lework-windows_amd64-0.18.4.zip](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/server/lework-windows_amd64-0.18.4.zip) |

校验和：[0.18.4/SHA256SUMS.txt](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.4/SHA256SUMS.txt)

## 快速开始

### 环境要求

- Go 1.25+
- Node.js / pnpm（构建控制面界面）
- PostgreSQL 与启用 JetStream 的 NATS（可用 `make run` 起本地依赖栈）
- 目标节点已安装 `opencode`

### 构建

```bash
git clone https://github.com/insmtx/lework.git
cd Lework
make build          # 构建 frontend/apps/control-plane 并生成 bundles/lework
```

只构建后端：

```bash
go build -o ./bundles/lework ./backend/cmd/lework/
```

未生成前端静态资源时，浏览器访问 `/` 会看到构建提示页，API 仍可用。

### 启动控制面

```bash
./bundles/lework serve \
  --listen 127.0.0.1:8787 \
  --nats-url nats://127.0.0.1:4222 \
  --database-url postgres://lework@127.0.0.1:5432/lework
```

默认只绑定回环地址。浏览器打开 `http://127.0.0.1:8787/`。
空库首次启动会创建管理员 `admin` / `admin123`，对外提供服务前先改密码。
注册令牌用 `./bundles/lework serve token` 查看。

### 启动节点 Agent

节点 agent 不强制要求配置文件，默认连接生产控制面
`ws://le.ckeyer.com/api/agent/connect`：

```bash
./bundles/lework agent
```

本机自建控制面时显式指定地址：

```bash
./bundles/lework agent --control-plane-url ws://127.0.0.1:8787/api/agent/connect
```

首次启动且本地没有凭证时，agent 会打印二维码与 5 位配对码；登录浏览器或手机后
扫码/输码，节点就归属到当前账号。凭证写在配置目录旁的 `node.credential`
（`0600`），默认目录不可写时用 `--credential-file` 指定可写位置；二维码被日志
刷走时用 `lework agent claim` 重印。

在节点本机想继续用 TUI 时，用 `lework opencode [directory]` 连接到 agent 管理的同一个 OpenCode service：

```bash
./bundles/lework opencode /path/to/project
```

需要固定节点名或工作目录时再写配置（`/etc/lework/agent.yaml`，也可以直接用
`lework agent --config` 指向统一的 `lework.yaml`）：

```yaml
control_plane_url: ws://127.0.0.1:8787/api/agent/connect
node_name: dev-box
workspace_roots:
  - /home/me/projects
opencode:
  binary: opencode
  port: 4096
  service_mode: shared
```

```bash
./bundles/lework agent --config /etc/lework/agent.yaml
```

`workspace_roots` 限制可创建 Session 和读取文件的目录；该节点 OpenCode 里已存在的项目目录及其 git worktree 也允许（用户可在客户端显式选择）。完整协议与排障见 [控制面运维](docs/operations/control-plane.md)。

## 开发指南

### 仓库结构

```text
Lework/
├── backend/
│   ├── cmd/lework/              # serve / agent 等进程入口
│   ├── internal/controlplane/   # 控制面：节点、事件、浏览器 API、agent 网关、PostgreSQL
│   ├── internal/agentd/         # 节点 agent：注册、OpenCode/Codex 监管、PTY、WSS 传输
│   ├── internal/infra/mq/       # NATS 发布/订阅
│   ├── pkg/messaging/           # 进程间协议类型与主题
│   └── config/                  # nats: / database: 两段共享配置
├── frontend/
│   ├── apps/control-plane/      # 浏览器控制面
│   ├── apps/mobile/             # 移动端（一等公民）
│   └── packages/                # 共享前端包
├── deployments/                 # build（镜像）、env（本地依赖栈）
├── docs/                        # product / architecture / design / frontend / operations
├── Makefile / go.mod / AGENTS.md / CONTRIBUTING.md / LICENSE
```

### 常用命令

```bash
make build                       # 构建控制面前端 + lework 二进制
make frontend-control-plane      # 只构建控制面静态界面
go test ./...                    # 默认测试
go test -p 1 ./...               # 与 CI 一致的串行测试
go test ./backend/cmd/lework ./backend/internal/agentd/...
go vet ./...
```

### 约定与注意

- **模块路径**：内部 import 使用 `github.com/insmtx/lework/...`；
- **控制面不实现 Agent Runtime**：不要为控制面新增自建 runtime、任务状态机或组织权限模型；
- **OpenCode 是唯一真相源**：不要复制 session / message / event 状态；
- **节点无入站端口**：所有连接由 agent 主动出站；
- 更完整的工程约束见根目录 [AGENTS.md](AGENTS.md)。

## 相关文档

| 文档 | 内容 |
|---|---|
| [docs/product/overview.md](docs/product/overview.md) | 产品定位与核心概念 |
| [docs/product/roadmap.md](docs/product/roadmap.md) | I0–I5 路线与退出标准 |
| [docs/product/current-limitations.md](docs/product/current-limitations.md) | 当前能力边界 |
| [docs/architecture/overview.md](docs/architecture/overview.md) | 目标架构 |
| [docs/architecture/as-built.md](docs/architecture/as-built.md) | 当前实现基线 |
| [docs/architecture/agent-runtime.md](docs/architecture/agent-runtime.md) | lework agent 与 OpenCode 边界 |
| [docs/operations/control-plane.md](docs/operations/control-plane.md) | 安装、启动、浏览器协议 |
| [docs/operations/mobile.md](docs/operations/mobile.md) | 移动端页面、登录、配对、推送与升级 |
| [docs/operations/troubleshooting.md](docs/operations/troubleshooting.md) | 排障 |
| [docs/operations/project-structure.md](docs/operations/project-structure.md) | 仓库结构索引 |
| [docs/README.md](docs/README.md) | 文档规范与索引 |
| [docs/frontend/overview.md](docs/frontend/overview.md) | 控制面前端架构 |
| [lework.ai](https://lework.ai/) | Lework 官网 |

## 贡献指南

我们欢迎各种形式的贡献——Issue、文档、代码、使用反馈。

- **提 Issue**：前往 [GitHub Issues](https://github.com/insmtx/lework/issues) 报告缺陷或提出功能建议；
- **提 PR**：Fork 本仓库 → 创建功能分支 → 提交变更 → 发起 Pull Request。建议先开 Issue 讨论设计；
- **开发约定**：动手前请阅读根目录 [AGENTS.md](AGENTS.md)（仓库结构、工程与代码规范）与上方[开发指南](#开发指南)。

## 社区与支持

- 使用问题 / 缺陷报告：[GitHub Issues](https://github.com/insmtx/lework/issues)
- 功能需求与讨论：同上，请带 `feature` / `discussion` 标签发起
- 产品官网：[lework.ai](https://lework.ai/)

## 许可证

Lework 依据 **[Lework Open Source License](./LICENSE)** 授权：以 Apache License 2.0 为基础，附加若干商业使用条件（英文文本具有法律效力）。涉及多租户 SaaS、LOGO 与版权信息等特定情形时，需联系维护者取得商业许可，详见 LICENSE 文件。
