# 当前实现基线

> 更新：2026-12-01 ｜ 主线：个人用户、单用户多节点 OpenCode 控制面
>
> 本文只描述已落地能力；目标架构见 `overview.md`，安装与协议细节见
> `../operations/control-plane.md`。

## 进程与连接

- 控制面：`lework serve`（或裸 `lework`），Go + PostgreSQL + NATS，默认回环绑定。
- 节点：`lework agent` 主动出站 WSS 到 `/api/agent/connect`，不监听入站端口。
- 执行引擎：agent 监管本机 `opencode serve`（可选 Codex app-server），只绑定
  `127.0.0.1`。
- 集群依赖：PostgreSQL 存节点、账号、项目索引与偏好；NATS（启用 JetStream）
  负责事件扇出、跨实例请求与 PTY 输出，多实例无需粘性会话。
- 客户端：`frontend/apps/control-plane`（Next.js，内嵌进二进制）与
  `frontend/apps/mobile`（Expo Android）。旧 `apps/web`、`apps/desktop` 已移除。

## 已实现能力

- **账号**：邮箱 + 密码登录/注册；空库首启创建管理员 `admin` / `admin123`；
  回环请求解析为管理员；`lework serve reset-password` 可离线重置。
- **节点归属**：agent 出码（二维码 + 5 位短码）或网页出码后 `lework agent --code`
  配对；凭证 `node.credential`（0600）；`--reset` 清除本地凭证重新配对。
- **多节点**：注册与心跳；离线请求返回 `409 node_offline`；同一 PostgreSQL +
  NATS 下的多实例共享节点状态并跨实例转发请求。
- **Session**：按绝对目录创建、发 prompt、中断、重命名、删除；查看消息、工具
  卡片、子会话与待处理权限。
- **项目**：跨节点聚合（OpenCode project id）、主节点选择、默认项目偏好。
- **Diff / 文件 / 终端**：按本轮消息读 diff；文件浏览、文本读取（单次 512 KiB）、
  图片/PDF/音视频内联预览、二进制下载与上传；Session 级持久 PTY。
- **计划任务**：按项目保存 cron 计划，支持立即运行、启停与最近一次结果。
- **会话归档**：逻辑归档写入账号偏好，重新进入页面后落到归档区。
- **移动端**：账号登录、会话、审批、文件、计划任务、推送与 App 内升级。
- **执行引擎**：OpenCode 为主，Codex app-server 可作为节点引擎；`lework opencode`
  与 `lework codex` 可连接 agent 管理的服务。

## 未实现

- 自动跨节点调度（I2）与跨节点 Git 任务上下文（I3）。
- 配置 / Action / 插件 / MCP 的写入与回滚（I4）。
- macOS launchd / Windows Service 的安装与验收、Windows ConPTY。
- Spark USB-C 实机验收。
- 组织、RBAC、多租户、计费、知识库：不在当前产品范围。

## 代码入口

- `backend/cmd/lework/` — `serve`、`agent`、`opencode`、`codex`、裸执行组合模式
- `backend/internal/controlplane/` — 节点注册表、账号与鉴权、事件中心、浏览器
  API、agent 网关、计划任务、推送、PostgreSQL 索引、内嵌界面
- `backend/internal/agentd/` — agent 守护、OpenCode/Codex 监管、配对、请求处理、
  WSS 传输
- `frontend/apps/control-plane/` — 浏览器界面
- `frontend/apps/mobile/` — Android 客户端
- `docs/operations/control-plane.md` — 安装、启动与协议细节
