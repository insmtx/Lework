# Lework 项目结构

> 更新：2026-12-01 ｜ 主线：个人用户、单用户多节点 OpenCode 控制面

## 入口

- `backend/cmd/lework/root.go` / `register.go` / `all.go` — 裸执行：控制面 + 节点 agent 同一进程
- `backend/cmd/lework/serve.go` — 控制面 `lework serve`（含 `token` / `reset-password`）
- `backend/cmd/lework/agent.go` / `agent_run*.go` — 节点 agent `lework agent`（`claim` / `version`）
- `backend/cmd/lework/opencode.go` / `codex.go` — 连接 agent 管理的 TUI
- `backend/cmd/lework/terminal.go` / `fileconfig.go` — 终端辅助与配置文件解析
- `frontend/apps/control-plane/` — 浏览器界面
- `frontend/apps/mobile/` — 移动端界面

## 后端

- `backend/internal/controlplane/` — 控制面
  - `node` / `agentgw` — 节点注册表与 agent 网关
  - `api` / `event` — 浏览器 API、SSE 事件中心
  - `accounts` / `authn` / `authz` — 账号、登录态与权限
  - `store` — PostgreSQL 索引与迁移（节点、账号、项目、计划、偏好）
  - `schedule` / `push` / `overview` — 定时计划、推送、总览聚合
  - `webui` — 内嵌的浏览器界面
- `backend/internal/agentd/` — agent 守护、OpenCode/Codex 监管、HTTP/SSE 客户端、
  请求处理、运行器、WSS 传输、节点配对、服务文件
- `backend/internal/infra/mq/` — NATS/JetStream 发布订阅；`mqtest` 是测试桩
- `backend/pkg/messaging/` — 进程间命令、事件信封、主题名与共享传输类型
- `backend/pkg/lework/` — 路径/家目录等跨进程约定
- `backend/config/` — 统一 `lework.yaml` 的 `nats:` / `database:` 两段

## 前端

- `frontend/apps/control-plane/` — 浏览器控制台（Next.js 静态导出），构建产物内嵌进 `webui/dist`
- `frontend/apps/mobile/` — Expo/React Native 客户端，一等公民
- `frontend/packages/control-ui/` — 会话控制台共享实现：节点侧栏、会话、审批、Diff、文件、终端、SSE；
  `ControlApiProvider` 注入 API/传输地址，`ControlAuthGate` 处理控制面登录。
- `frontend/packages/app-ui/` — 页面级组件与控制台外壳
- `frontend/packages/store/` — 状态、API 客户端与持久化
- `frontend/packages/api/` — 控制面 HTTP 客户端与类型
- `frontend/packages/tool-view/` — 工具调用展示
- `frontend/packages/ui/` / `design-tokens/` / `styles/` — 基础组件与主题

旧 `frontend/apps/web`、`frontend/apps/desktop` 已移除；新功能只改
`control-plane`、`mobile` 与共享包。

## 部署

- `deployments/build/` — `Dockerfile.base`（运行时基础镜像）与 `Dockerfile.lework`（编译内嵌界面的二进制）
- `deployments/env/` — 本地依赖栈：PostgreSQL + JetStream NATS（`make run`）

## 文档

- [../product/overview.md](../product/overview.md)
- [../architecture/overview.md](../architecture/overview.md)
- [../architecture/as-built.md](../architecture/as-built.md)
- [../operations/control-plane.md](control-plane.md)
- [../operations/mobile.md](mobile.md)
