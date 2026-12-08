# 排障

> 更新：2026-12-01

## 节点离线

- 检查 `lework agent` 进程与 `/api/agent/connect` 连接；控制面返回 `409 node_offline`。
- 首次加入需要配对：默认连生产控制面，自建部署用 `--control-plane-url` 覆盖；
  终端被日志刷走时执行 `lework agent claim` 重印配对码。
- 凭证失效（控制面删过节点或数据库重置）时 agent 不会自动重新配对：先在节点机
  停掉 agent，执行 `lework agent --reset`，再重新扫码/输码。
- 控制面目录不可写时用 `--credential-file` 指定 `node.credential` 的落点。

## 登录失败

- 空库首启默认管理员是 `admin` / `admin123`；对外服务前先改密码。
- 忘记密码在运行控制面的机器上执行 `lework serve reset-password`。
- 非回环访问必须带账号会话；经反向代理时要保留 `X-Forwarded-For` 等转发头。

## OpenCode / Codex 未启动

- 查看 agent 日志；确认 `opencode`（或 `codex`）在 PATH，端口未被占用。
- 执行引擎只应绑定 `127.0.0.1`。

## PTY / 文件失败

- 路径必须在 `workspace_roots` 内，且为绝对路径。
- 预览上限 50 MiB（文本与媒体一致），超出请下载；上传下载不限大小。

## Diff 为空

- 仅 git 工作区支持；非 git 目录返回空 diff。
