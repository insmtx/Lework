<div align="center">

<!--
  素材说明：
  - badge（license / go / web / website）：仓库内置自包含 SVG，见 docs/images/badges/，不依赖外网。
  - logo：docs/images/logo.png（原始素材见 docs/images/logo.svg）。
-->
<img src="./docs/images/logo.png" width="120" height="120" alt="Lework" />

# Lework

**多台机器，多个 AI Agent，一个协同控制面。**

开源、可自托管、企业级品质的多节点 AI Agent 控制面。

> 把分散在各台机器上的节点、项目、会话、审批、文件、终端与用量统一纳管——浏览器、桌面、手机，随时随地协同管理你的 AI 工作。

[![License](./docs/images/badges/license.svg)](./LICENSE)
![Go](./docs/images/badges/go.svg)
![Web](./docs/images/badges/web.svg)
[![Website](./docs/images/badges/website.svg)](https://lework.ai/)

**目录** · [为什么是 Lework](#为什么是-lework) · [多节点协同管理](#多节点协同管理) · [核心能力](#核心能力) · [支持的 Agent 引擎](#支持的-agent-引擎) · [三种打开方式](#三种打开方式) · [典型工作流](#典型工作流) · [系统架构](#系统架构) · [下载安装](#下载安装) · [快速开始](#快速开始) · [开发指南](#开发指南) · [相关文档](#相关文档) · [许可证](#许可证)

</div>

---

## 为什么是 Lework

你的 AI 助手不止一个，机器也不止一台：笔记本、工作站、服务器、DGX Spark 上可能各自跑着不同的 Agent，会话、审批和产出却散落各处。机器一多，麻烦就来了：

- **每台机器一个入口**，切换、查看、审批、恢复全靠人记；
- **离开电脑就失控**，审批卡住、任务跑完或失败，人都不知道；
- **多机没有统一视图**，不知道哪个项目、哪台机器上还有会话在跑；
- **模型与密钥散落各处**，改一个配置要逐台机器登录；
- **花了多少不知道**，轮次、token、成本、耗时没有统一账单；
- **远程节点没有公网 IP**，不想开端口，更不想配 SSH。

**Lework 不替换你的 AI Agent，也不重复造一个 Agent Runtime。** 它做的事是：把散落在多台机器上的 Agent 能力收进一个统一控制面，让会话、审批、文件、终端、模型、用量与定时任务都能在一个地方管理。

你继续用顺手的 Agent 和模型；Lework 负责把它们组织起来，并让你随时随地把控全局。

## 多节点协同管理

Lework 的核心不是一个单机 AI 客户端，而是**一台控制面协同管理多台机器上的多个 Agent**：

```text
          浏览器 / 桌面 / 手机（同一份状态）
                        │
               Lework 控制面（lework serve）
        ┌───────────────┼───────────────┬───────────────┐
        ▼               ▼               ▼               ▼
   笔记本节点        工作站节点        服务器节点      DGX Spark 节点
   lework agent     lework agent     lework agent     lework agent
   OpenCode/Codex   OpenCode/Codex   ...              ...
```

- **一次纳管，所有节点一个视图**：节点通过二维码或 5 位配对码归属账号，在线状态、心跳与断线重连实时可见；桌面端连接控制面后可一键把本机加入当前控制面，节点随应用启停。
- **跨节点项目聚合**：同一项目在不同机器上的目录可通过合并偏好归到同一张项目卡，并设置主节点与默认项目；项目、任务、会话与计划任务统一按合并结果展示，列表可按节点与在线状态筛选。
- **选节点发起，跨端接力处理**：从首页选定电脑、项目、Agent 与模型发起任务；在任一节点上继续会话、审批、问答、查看 Diff、浏览文件或打开终端。电脑上没处理完，手机上接着批、接着发。
- **多引擎同节点并存**：一个节点可同时接入 OpenCode、Codex、DSH、PI，会话按项目聚合，按引擎能力自动展示或降级操作。
- **统一配置与账单视角**：按节点管理默认模型与 Provider；用量按天、项目、节点、模型统计并核对到会话与轮次；计划任务按项目与节点执行并推送结果。
- **随时加机器，不暴露节点**：`lework agent` 主动出站 WSS 连接控制面，无需公网 IP、入站端口或 SSH；`workspace_roots` 限制可访问目录，节点凭证 `0600` 本机保存。
- **控制面自身可扩展**：本地模式用 SQLite + 进程内总线一键启动；集群模式用 PostgreSQL + NATS JetStream 支持多实例，无需粘性会话。

> 当前协同边界：已支持跨节点聚合、筛选、按节点发起与接管会话、项目合并与主节点设置；自动跨节点调度（I2）与跨节点 Git 任务上下文（I3）仍在路线图中，见[当前能力边界](docs/product/current-limitations.md)。

## 核心能力

| 能力 | 你能得到什么 |
|---|---|
| **多节点协同管理** | 节点注册、在线状态、项目目录、会话与审批跨机器聚合；项目合并偏好与主节点设置，手机、网页、桌面看到同一份状态 |
| **多 Agent 统一会话** | 一个节点可接入多种执行引擎；会话按项目聚合，统一查看消息、工具调用、思考过程、子会话与审批，按引擎能力自动展示可用操作 |
| **移动端优先** | Android App 覆盖登录、会话、审批、文件、计划任务、用量与推送；审批和执行完成推送不同提示音，点通知直达对应会话 |
| **零入站端口** | `lework agent` 主动出站 WSS 连接控制面，断线自动重连；节点无需公网 IP，不用开端口，也不用 SSH |
| **扫码即接入** | 节点出码后，在浏览器或手机扫码 / 输入 5 位配对码即可归属当前账号；凭证保存在本机 `node.credential`（0600） |
| **实时掌控执行** | 流式消息、工具调用状态、权限审批、问答表单；执行中可以继续发消息，选择立即发送或排队发送，排队消息持久化且可取消 |
| **Diff / 文件 / 终端** | 按轮次查看代码变更；浏览、上传、下载与在线预览文本、Markdown、图片、PDF、音视频；Session 级持久终端直接排障 |
| **会话效率工具** | 重命名、归档、从任一轮回复分叉新会话（按引擎能力）、草稿自动保存、附件上传、`@技能` 与 `/命令` 内联选择、复制与语音朗读 |
| **模型与 Provider 管理** | 按节点查看和切换默认模型，管理自定义 OpenAI 兼容 Provider 与 API Key；新建或继续会话时按需切换模型 |
| **用量与成本看板** | 统计运行时长、轮次、输入/输出/推理/缓存 token 与成本；支持按天、按小时、项目、节点、模型查看趋势和排行，并可核对到会话与轮次 |
| **计划任务** | 按项目创建每天、每周或固定间隔任务；支持启停、立即运行、编辑、删除、执行记录，以及按关键词筛选结果后推送通知 |
| **项目与任务流** | 跨节点项目聚合、主节点与默认项目设置、节点筛选、最近会话置顶、任务归属判断与首页直接发起任务 |
| **通知与提醒** | 审批与完成推送、后台标签页提醒、App 本地完成通知；通知可指向具体会话，审批与完成使用不同提示音 |
| **自托管与私有化** | 单文件二进制内嵌控制面；本地模式用 SQLite + 进程内总线一键启动，生产模式用 PostgreSQL + NATS 支持多实例与事件扇出 |
| **多端覆盖** | 浏览器控制台、桌面客户端（macOS / Windows / Linux）、Android App；App 支持应用内检查、下载与安装升级 |

## 支持的 Agent 引擎

Lework 用统一的节点协议和会话模型接入不同执行引擎，一个节点可以同时驱动多种引擎：

| 引擎 | 说明 |
|---|---|
| **OpenCode** | 内置接入 |
| **Codex** | 内置接入，按本机安装情况启用 |
| **DSH** | 内置接入，按本机安装情况启用 |
| **PI** | 内置接入，按本机安装情况启用 |

- 会话列表自动合并节点上各引擎的历史，不需要在多个工具间来回切换；
- 模型选择、审批、问答、文件与终端等界面按引擎实际能力自动展示或降级；
- 引擎通过统一接口接入，新增引擎不需要重做控制面；
- 你熟悉的本地入口仍然可用：`lework opencode`、`lework codex`、`lework dsh` 可以直接连接 `lework agent` 管理的本机服务。

## 三种打开方式

**浏览器控制台**：完整能力入口，适合大屏并排查看会话、Diff、文件与终端。

**桌面客户端**：macOS / Windows / Linux，安装即用，内置控制面入口与自动更新。

**Android App**：把高频操作装进口袋——一句话发任务、看进度、批审批、翻文件、查用量、管计划任务；锁屏收到审批或完成通知时，不用打开电脑也能处理。

> 会话、消息、Diff、权限与文件的事实仍以对应执行引擎为准；Lework 不复制第二套状态，避免多端漂移。

## 典型工作流

```text
1. 添加一台机器
   节点机启动 lework agent → 扫码 / 输入配对码 → 节点归属到账号

2. 发起任务
   首页直接输入一句话，或选项目 / 选电脑 → 发送给选定的 Agent 与模型

3. 实时跟进
   看消息、工具调用与审批；离开电脑后在手机上批准、拒绝、继续或排队

4. 收尾与复盘
   看 Diff、浏览文件、打开终端；在用量页查看耗时、轮次、token 与成本

5. 让重复工作自动跑
   配置每天 / 每周 / 固定间隔计划任务，按关键词筛选结果并推送提醒
```

一个窗口管理多台机器上的多个 Agent，不必为每台机器开一个终端，也不必一直守在电脑前。

## 系统架构

```text
Browser (Next.js) / Desktop (Electron) / Mobile (Expo)
    │ HTTP + SSE + WebSocket
    ▼
Lework Control Plane (Go + PostgreSQL + NATS, `lework serve`)
    │ WSS outbound（节点主动连接，无入站端口）
    ▼
lework agent (`lework agent`) ──► OpenCode / Codex / DSH / PI (127.0.0.1)
```

- **控制面**：节点注册表、账号与鉴权、事件中心、浏览器 API、Agent 网关、计划任务、推送、用量采集与存储；
- **节点侧**：`lework agent` 负责注册、心跳、本机执行引擎监管、PTY、文件与本地代理；
- **本地模式**：`lework serve --local` / `lework --local` 用 SQLite 与进程内事件总线运行，不需要 PostgreSQL 与 NATS；
- **集群模式**：PostgreSQL 存节点、账号、项目索引、用量与偏好，NATS（启用 JetStream）负责事件扇出、跨实例请求与 PTY 输出，多实例无需粘性会话；
- **安全边界**：非回环监听要求账号登录；节点凭证 0600 保存；`workspace_roots` 限制可访问目录；会话令牌不会出现在 URL、日志或通知负载中。

详见 [架构概览](docs/architecture/overview.md) 与 [当前实现基线](docs/architecture/as-built.md)。

## 下载安装

预构建产物发布在 COS，当前稳定版为 **v0.18.40**（最新版本号以
[LATEST.txt](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/LATEST.txt) 为准）。
换版本时把链接路径里的 `0.18.40` 替换成目标版本即可。

### 桌面客户端

| 平台 | 安装包 |
|---|---|
| macOS Apple Silicon | [Lework-0.18.40-mac-arm64.dmg](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/darwin/arm64/Lework-0.18.40-mac-arm64.dmg) |
| macOS Intel | [Lework-0.18.40-mac-x64.dmg](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/darwin/x64/Lework-0.18.40-mac-x64.dmg) |
| Windows x64 | [Lework-0.18.40-win-x64.exe](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/win32/x64/Lework-0.18.40-win-x64.exe) |
| Linux x64 | [AppImage](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/linux/x64/Lework-0.18.40-linux-x86_64.AppImage) · [deb](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/linux/x64/Lework-0.18.40-linux-amd64.deb) |

### Android

COS 不提供 `.apk` 直接下载，Android 安装包以 zip 分发，解压后安装（也支持 App 内升级）：

- [lework-android-0.18.40.zip](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/android/lework-android-0.18.40.zip)

### 服务端 / 节点二进制

单文件二进制同时包含 `lework serve` 与 `lework agent`，控制面界面已内嵌。

| 平台 | 包 |
|---|---|
| Linux amd64 | [lework-linux_amd64-0.18.40.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/server/lework-linux_amd64-0.18.40.tar.gz) |
| Linux arm64 | [lework-linux_arm64-0.18.40.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/server/lework-linux_arm64-0.18.40.tar.gz) |
| macOS arm64 | [lework-darwin_arm64-0.18.40.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/server/lework-darwin_arm64-0.18.40.tar.gz) |
| macOS amd64 | [lework-darwin_amd64-0.18.40.tar.gz](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/server/lework-darwin_amd64-0.18.40.tar.gz) |
| Windows amd64 | [lework-windows_amd64-0.18.40.zip](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/server/lework-windows_amd64-0.18.40.zip) |

校验和：[0.18.40/SHA256SUMS.txt](https://leros-1395325824.cos.ap-beijing.myqcloud.com/application/0.18.40/SHA256SUMS.txt)

## 快速开始

### 环境要求

- Go 1.25+
- Node.js / pnpm（构建控制面界面）
- 目标节点已安装你使用的 Agent 引擎（内置支持 OpenCode、Codex、DSH、PI）
- 生产/集群模式需要 PostgreSQL 与启用 JetStream 的 NATS（可用 `make run` 起本地依赖栈）；本地模式无需外部依赖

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

### 方式一：本地一键启动

零外部依赖，控制面与节点 Agent 同进程运行（SQLite + 进程内总线）：

```bash
./bundles/lework --local --listen 127.0.0.1:8787
```

浏览器打开 `http://127.0.0.1:8787/`。空库首次启动会创建管理员 `admin` / `admin123`，对外提供服务前请先改密码。

### 方式二：控制面与节点分部署

启动控制面：

```bash
./bundles/lework serve \
  --listen 127.0.0.1:8787 \
  --nats-url nats://127.0.0.1:4222 \
  --database-url postgres://lework@127.0.0.1:5432/lework
```

默认只绑定回环地址；需要对手机/远程访问时监听 `0.0.0.0:8787` 或放在 TLS 反向代理之后。注册令牌用 `./bundles/lework serve token` 查看。

在节点机器上启动 Agent，并连接你的控制面：

```bash
./bundles/lework agent --control-plane-url ws://<控制面地址>/api/agent/connect
```

首次启动且本地没有凭证时，Agent 会打印二维码与 5 位配对码；登录浏览器或手机后扫码 / 输码，节点就归属到当前账号。凭证写在配置目录旁的 `node.credential`（`0600`），默认目录不可写时用 `--credential-file` 指定可写位置；二维码被日志刷走时用 `lework agent claim` 重印。

需要固定节点名或工作目录时再写配置（`/etc/lework/agent.yaml`，也可以直接用 `lework agent --config` 指向统一的 `lework.yaml`）：

```yaml
control_plane_url: ws://127.0.0.1:8787/api/agent/connect
node_name: gpu-box
workspace_roots:
  - /home/me/projects
```

```bash
./bundles/lework agent --config /etc/lework/agent.yaml
```

`workspace_roots` 限制可创建会话和读取文件的目录；该节点上已存在项目的目录及其 git worktree 也允许（用户可在客户端显式选择）。完整协议与排障见 [控制面运维](docs/operations/control-plane.md)。

### 命令行管理

`lework ctl` 可用节点凭证调用控制面，适合脚本和自动化：

```bash
./bundles/lework ctl meta
./bundles/lework ctl task list --date 2026-12-15
./bundles/lework ctl schedule list
```

## 开发指南

### 仓库结构

```text
Lework/
├── backend/
│   ├── cmd/lework/              # serve / agent / ctl 等进程入口
│   ├── internal/controlplane/   # 控制面：节点、账号、事件、API、网关、用量、计划任务、PostgreSQL
│   ├── internal/agentd/         # 节点 agent：多引擎监管、配对、PTY、WSS 传输
│   ├── internal/infra/mq/       # NATS 发布/订阅与进程内总线
│   ├── pkg/messaging/           # 进程间协议类型与主题
│   └── config/                  # 共享配置段
├── frontend/
│   ├── apps/control-plane/      # 浏览器控制面
│   ├── apps/desktop/            # 桌面客户端
│   ├── apps/mobile/             # Android 客户端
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
- **执行引擎是事实来源**：不要复制 session / message / event 状态；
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
| [docs/architecture/agent-runtime.md](docs/architecture/agent-runtime.md) | agent 与执行引擎边界 |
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
