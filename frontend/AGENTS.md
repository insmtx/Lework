# frontend/AGENTS.md

在 `frontend/` 下工作时先读这份。仓库级约定见 `../AGENTS.md`，这里只约束前端数据流。

## 数据所有权（最重要）

**一类数据只有一个 owner；owner 订阅事件；页面只读，不自己拉。**

前端没有全局 store，这是刻意的：会话、消息、权限都是服务端状态的投影，复制成
客户端状态机就会和 OpenCode 分叉（见根 `AGENTS.md` 的分层规则）。跨页面共享靠
已有的 Provider 完成：

| 数据 | owner | 更新方式 |
|---|---|---|
| 节点、项目、会话列表、overview、已读水位 | `packages/control-ui/src/console-app/workspace-provider.tsx`（控制面/PC/Web）<br>`apps/mobile/src/ui/app-shell.tsx`（移动端） | `useControlEvents` 消费状态事件，按事件类型去抖重拉对应快照 |
| 会话执行状态 | 服务端 `overview` 投影 | 增量 `applyEvent`；页面不得自建并存的第二份状态 |
| 当前会话的消息/审批/表单 | `control-ui/src/console.tsx`<br>`mobile/src/session/use-session.ts` | 快照 + 增量，只属于该会话 |

具体规则：

- **列表的成员与标题只能靠重拉快照**：`session.created|updated|deleted` 触发，去抖成
  一次；重连（`resync`、AppState 回前台）也要对账。不要让页面各拉一份，否则侧栏和
  会话页会各显示一份快照。
- **页面不得自己 fetch owner 已经持有的数据**。需要切片时传下去或按节点/项目过滤。
  只有该页面独有、生命周期与页面一致的数据，才允许页面自己拉。
- 新增列表类数据先问：谁拥有它？能放进现有 Provider 就不要新开 hook 自拉。
- **不要为了共享引入 zustand / redux / react-query / swr**：Context + 事件已经够用，
  第二套状态容器只会再分叉一次。
- 重连兜底放在 owner 里，不要塞回页面 focus。

已知例外（待收敛，不要照抄）：`apps/mobile/app/projects/[key].tsx` 仍用
`useProjectSessions` 自拉项目会话，应并入 AppShell 的会话列表。

## 其它前端约定

- 移动端是一等公民：新功能先保证手机可用，网页入口是补充。
- 纯逻辑抽成可测函数（`src/*/model.ts` 或同目录 `.ts`），单测跟随。移动端没有 hook
  测试环境，别为测 hook 引入新依赖。
- 提交前在 `frontend/` 跑 `pnpm -r typecheck && pnpm -r test`；CI 还会跑控制面构建和
  biome。
