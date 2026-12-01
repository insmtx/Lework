# Lework 项目结构

> 更新：2026-12-01 ｜ 主线：个人用户、单用户多节点 OpenCode 控制面

## 入口

- `backend/cmd/lework/root.go` / `register.go` / `all.go` — 裸执行：控制面 + 节点 agent 同一进程
- `backend/cmd/lework/serve.go` — 控制面 `lework serve`
- `backend/cmd/lework/agent.go` / `agent_run*.go` — 节点 agent `lework agent`
- `backend/cmd/lework/opencode.go` / `codex.go` — 连接 agent 管理的 TUI
- `frontend/apps/control-plane/` — 浏览器界面
- `frontend/apps/mobile/` — 移动端界面

## 后端

- `backend/internal/controlplane/` — 节点注册表、事件中心、浏览器 API、agent 网关、PostgreSQL 索引与迁移、审批推送、内嵌界面
- `backend/internal/agentd/` — agent 守护、OpenCode/Codex 监管、HTTP/SSE 客户端、请求处理、运行器、WSS 传输、节点配对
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
- `frontend/packages/design-tokens/` — 两端共用的颜色/圆角/阴影 token

## 部署

- `deployments/build/` — `Dockerfile.base`（运行时基础镜像）与 `Dockerfile.lework`（编译内嵌界面的二进制）
- `deployments/env/` — 本地依赖栈：PostgreSQL + JetStream NATS（`make run`）

## 文档

- [../product/overview.md](../product/overview.md)
- [../architecture/overview.md](../architecture/overview.md)
- [../architecture/as-built.md](../architecture/as-built.md)
- [../operations/control-plane.md](control-plane.md)
