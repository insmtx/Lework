# 前端概览

> 更新：2026-12-01 ｜ 应用：`frontend/apps/control-plane/`、`frontend/apps/mobile/`

## 职责

- 客户端只访问控制面，不直连节点，不保存节点凭证。
- 展示节点、项目、Session、消息/工具/审批、Diff、文件、PTY、计划任务。
- 账号登录后只看到自己（或共享给自己）的节点；移动端与浏览器共用同一套 API。
- 执行状态以控制面与对应执行引擎（OpenCode / Codex）为准，前端只保存 UI 偏好。

## 应用

- `apps/control-plane`：Next.js 静态导出，构建产物内嵌进 `backend/internal/controlplane/webui/dist`，
  由 `lework serve` 直接提供；页面入口是新任务、项目、我的电脑、待处理、设置。
- `apps/mobile`：Expo + React Native（Android），一等公民；登录、会话、审批、
  文件、计划任务、推送与 App 内升级。详见 `../operations/mobile.md`。
- 旧 `apps/web`、`apps/desktop` 已移除，不再新增页面变体。

## 共享包

- `packages/control-ui`：会话控制台实现（节点侧栏、会话、审批、Diff、文件、终端、SSE）。
- `packages/app-ui`：页面级组件与控制台外壳。
- `packages/store`：状态、API 客户端与持久化。
- `packages/api`：控制面 HTTP 客户端与类型。
- `packages/tool-view`：工具调用展示。
- `packages/ui` / `design-tokens` / `styles`：基础组件、颜色与主题。

## 通信

- HTTP + SSE（`/api/events`）+ 同源 WebSocket（PTY）。
- 浏览器用 `lework_session` cookie；移动端用登录响应里的 Bearer token。
- 所有请求走同源相对路径（移动端走显式控制面地址）。

## 约束

- 不引入旧 Web 主界面的项目/任务/组织模型。
- 不把 Session 消息复制成第二状态机。
