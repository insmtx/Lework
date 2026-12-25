# 当前能力边界（2026-12）

> 基线：`main`，2026-12-01。以代码与 `operations/control-plane.md` 为准。

## 今天可用

- 控制面：`lework serve`，默认绑定回环；节点、账号、项目索引存 PostgreSQL，
  事件与跨实例请求走 NATS（需启用 JetStream），支持多实例共享。
- 账号：邮箱 + 密码登录与注册；空库首启创建 `admin` / `admin123`；支持修改
  密码和 `lework serve reset-password` 离线重置。
- 节点：`lework agent` 主动出站 WSS 注册、心跳、断线重连；节点通过二维码或
  配对码归属到账号，凭证保存在 `node.credential`（0600）。
- 执行引擎：agent 管理本机 `opencode serve`，可选 Codex app-server；只绑定回环。
- Session：按工作目录创建、发 prompt、中断、重命名、删除；查看消息、工具、
  子会话与权限请求。
- Diff / 文件 / 终端：按本轮消息读 diff；目录内文件浏览、上传与下载；Session
  级持久 PTY。
- 项目与计划：跨节点项目聚合、主节点选择、默认项目、按项目定时执行。
- 会话归档：逻辑归档与取消归档（延后重排，不改 OpenCode 数据）。
- 项目归档：按账号逻辑归档与取消归档（Web/手机端项目列表与详情页可操作），项目列表
  沉底并分区展示、`ctl task list` 默认过滤、归档项目定时计划自动跳过，数据与历史仍可查看。
- 客户端：浏览器控制台与 Android App；移动端支持登录、审批、文件、计划任务、
  推送与 App 内升级。
- 安全：账号会话、节点配对凭证、`workspace_roots` 边界、节点无入站端口。

## 尚未实现

- 自动跨节点调度（I2）与跨节点 Git 任务上下文（I3）。
- 配置 / Action / 插件 / MCP 的写入与回滚（I4）。
- macOS launchd / Windows Service 的安装与验收、Windows ConPTY。
- Spark USB-C 实机验收；桌面客户端（旧 Electron 壳已随旧产品线移除）。
- iOS 客户端；手机端仍只覆盖 Android。
- 组织、RBAC、多租户、计费、知识库：不在当前产品范围。

## 明确不做

- 自建 Agent Runtime。
- 复制 OpenCode 的 session/message/event 状态。
- 组织、部门、成员、邀请、审计、配额。

## 已知限制

- 节点在实例间重连的瞬间，新旧 `cp.node.<id>.request` 队列组订阅会短暂并存。
  若转发请求恰好被旧订阅处理，会返回 `node_offline`；重试即可落到新实例。
- `lework agent` 首次配对需要能访问控制面；默认控制面地址是生产环境的
  `ws://le.ckeyer.com/api/agent/connect`，自建部署需显式覆盖。
- `workspace_roots` 内的路径才可创建会话与读写文件；节点 OpenCode 里已有的
  外部项目目录可在客户端显式选择。
- 移动端不接 FCM 时，进程被系统回收后收不到后台推送。

## 验证状态

- 协议与运维细节以 `docs/operations/control-plane.md` 为准；I0 结论见
  `../design/2026-11-01-i0-findings.md`。
