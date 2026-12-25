# PC 控制台侧栏完整逻辑（A 方案）

- 日期：2026-12-07
- 状态：已实现（v0.18.12）；v0.18.60 移除侧栏「会话」一级入口，其余保留
- 范围：`frontend/packages/app-ui`、`frontend/packages/control-ui`、
  `frontend/apps/{control-plane,web,desktop}`；不含 `frontend/apps/mobile`
- 前置：`docs/design/2026-12-05-pc-console-two-column-design.md`（已上线的两栏布局）

## 1. 问题

两栏布局已经落地，但侧栏的身份只落实了一半：它是全局常驻的导航，却只有
`/workspaces/console` 这一页会往下半部分塞会话列表，而这份数据由 `ControlConsole`
持有。离开控制台时 `ControlConsole` 卸载，侧栏下半部分瞬间变空、选中会话与滚动
位置丢失；回来时重新挂载，又跳回列表第一条。同一个位置在「满」和「空」之间硬切，
这是交互不连贯的根因。

由此派生出的断点（均已对代码确认）：

1. `/workspaces/console` 被 `isRouteActive(..., "workspaces")` 判成「项目」高亮，
   但侧栏下半部分显示的是会话，高亮与内容对不上。
2. 侧栏没有一级「会话」入口，控制台只能从项目页、待处理深链或新建任务进入。
3. 项目、定时、电脑、待处理、设置页的侧栏下半部分是空白。
4. 点会话分组的项目名会跳项目页，整份会话列表随之消失。
5. 桌面端点会话只改内部 state，不写 URL；刷新、后退、分享都回不到当前会话。
6. 收起按钮在品牌行右上，展开按钮在内容标题栏左侧，点击后控件跳到屏幕另一头。
7. 导航第一项「新任务」和会话区标题栏的「＋ 新任务」重复，垂直距离很近。
8. 导航与会话列表之间没有可见分隔，会话区看起来像第六个导航项。

## 2. 目标与非目标

目标：

1. 侧栏在所有页面都有稳定内容：上半部导航，下半部「最近会话」。
2. 选中会话是一等状态：跨页面保留，写进 URL，刷新/深链可恢复。
3. 「会话」成为一级导航入口，且导航高亮与内容一致。
4. 点会话在任何页面都能直接打开控制台并选中它。
5. 收起/展开用同一个控件、同一个位置表达。
6. 侧栏的两级层级（板块 / 条目）在视觉上成立。
7. 只有一份会话数据源、一条 SSE 连接；不新增后端接口。

非目标：

- 不改 `frontend/apps/mobile`（React Native）；窄屏浏览器行为保持改造前。
- 不做 768–1023 抽屉、导航组折叠（仍按原设计延后）。
- 不把消息、权限、表单、Diff、终端状态上移；它们仍属于当前会话面板。
- 不在控制面复制 OpenCode 会话状态。

## 3. 方案取舍

| 方案 | 做法 | 代价 |
|---|---|---|
| A（已选） | 会话数据上移到 `ConsoleShell`，所有页面侧栏都显示最近会话 | 一次数据归属重构，测试面较广 |
| B | 控制台作为独立「会话」板块，其它页侧栏只留导航 | 改动小，但「半空侧栏」仍在，只是有了名字 |

选 A：两栏产品的前提是侧栏在每一页都有稳定内容，B 只是把断层解释得更合理。

## 4. 数据归属

新增 `ConsoleWorkspaceProvider`，挂在 `ConsoleShell` 的鉴权门禁之内、
`Shell` 之外，是侧栏数据的唯一持有者：

```
ControlApiProvider
└─ ControlAuthGate
   └─ ConsoleWorkspaceProvider   ← 节点/项目/会话/概览/已读/归档/选中/SSE
      └─ Shell                   ← 品牌、导航、侧栏挂载点
         ├─ ConsoleSidebarBridge ← 把 SessionSidebar portal 进左侧栏
         └─ children             ← 各页面（控制台只剩 SessionPanel）
```

| 数据 | 归属 | 原因 |
|---|---|---|
| 节点列表、项目列表 | Provider | 侧栏分组与所有页面共用；15s 轮询只跑一份 |
| 跨节点会话（在线节点） | Provider | 侧栏在每一页都要有内容 |
| 会话状态/待处理数（overview） | Provider | 侧栏行的底色、未读与待处理角标 |
| 已读水位（watermarks） | Provider | 任何页面点会话都要清未读 |
| 归档标记 | Provider | 侧栏排序与行样式 |
| 选中会话（nodeID + sessionID） | Provider | 跨路由保留，写 URL |
| 会话消息、权限、表单、目录 catalog | `ControlConsole` | 只属于当前面板，换会话才需要 |
| 完成提示音、标题角标 | `ControlConsole` | 保持现有行为，不在全局页弹通知 |
| 侧栏宽度/收起 | 既有 layout store | 不变 |

Provider 对外只暴露一个 hook `useConsoleWorkspace()`，下面这些消费方不再各自取数：

- `ConsoleSidebarBridge`：渲染侧栏。
- `ControlConsole`：取选中会话、节点、错误与事件流；仍自己管面板数据。

### 4.1 Provider 契约

```ts
interface ConsoleWorkspace {
  // 只读数据
  nodes: NodeView[];
  projects: ProjectSummary[];
  sessions: SessionRef[];               // 所有在线节点
  overview: OverviewNode[];
  loading: { nodes: boolean; sessions: boolean };
  errors: { nodes: string | null; projects: string | null; sessions: string | null };

  // 选中
  selection: { nodeID: string; sessionID: string } | null;
  selectedNode: NodeView | null;
  selectedSession: Session | null;
  selectSession(nodeID: string, sessionID: string): void;      // 用户点击
  syncRouteSelection(node?: string | null, session?: string | null): void; // URL → 状态
  ensureSelection(): void;                                     // 控制台无选中时兜底

  // 侧栏派生
  unreadOf(nodeID, sessionID, updatedAt): boolean;
  stateOf(nodeID, sessionID): SessionState | undefined;
  pendingOf(nodeID, sessionID): number;
  archivedOf(nodeID, sessionID): boolean;
  markedArchivedOf(nodeID, sessionID): boolean;
  toggleArchived(nodeID, sessionID): void;
  refresh(): void;

  // 事件
  events: {
    connected: boolean;
    subscribe(listener: (event: ControlEvent) => void): () => void;
    resyncTick: number;
  };

  // 导航
  openNewTask(): void;                 // navigation.goToRoute("chat")
  openProject(key: string): void;      // 默认 workspacePath(key)，宿主可覆盖
}
```

## 5. 选中会话的状态机

选中是「节点 + 会话 id」二元组，来源优先级固定：

```
URL 参数（node + session 同时存在）
  > 上次选中（localStorage，且校验仍存在）
  > 控制台页自动选最近一条
  > 空（面板显示空态）
```

### 5.1 初始化

1. Provider 挂载时读 `localStorage["lework.console.selection"]`，解析失败按没有处理。
2. 节点与会话列表到达后校验：节点必须存在，会话必须在 `sessions` 里；不满足就丢弃。
3. 不满足时 `selection = null`，控制台页再走 `ensureSelection()`。

### 5.2 URL 同步

- 控制台页把 `?node=&session=` 传给 `ControlConsole` 现有的
  `initialNodeID`/`initialSessionID`；`ControlConsole` 在参数变化时调用
  `syncRouteSelection()`。
- 两个参数都为空时**不清空**选中：裸路径进入控制台应保留上次会话。
- 只有一个参数时忽略，视为无效深链。
- 选中变化时：
  - 当前路径是 `/workspaces/console` → `navigation.replacePath(consoleSessionPath(...))`，
    不产生历史记录；清空选中时回到裸路径。
  - 其它页面由 `selectSession()` 主动 `navigation.goToPath(...)`（push），
    这样后退能回到原来的页面。
- `replacePath` 是 `AppNavigation` 的新可选能力；宿主用各自路由实现
  （Next `router.replace`，桌面 `navigate(path, { replace: true })`）。缺省时退回
  `history.replaceState`。

### 5.3 自动兜底

`ensureSelection()` 只在「当前路径是控制台 + 选中为空 + 会话已加载」时生效，
取最近更新的一条（优先未归档）。用户主动通过侧栏选中后不会因为新会话出现而跳走。
没有会话时保持空态。

### 5.4 何时清空

会话列表加载完成、当前选中不在列表中（被删除，或所在节点离线）时清空并删除
localStorage。之后控制台页的兜底会自动选最近一条，避免停在空面板。

### 5.5 已读

只有用户点击会话时 `markRead`。自动兜底与深链打开不改水位，保持现有语义。

## 6. 导航模型

### 6.1 一级入口

顺序：**新任务 / 会话 / 项目 / 定时任务 / 我的电脑 / 待处理**，底部分隔线后是设置与账号。

- 新增 `AppRoute = "console"`，标签「会话」，图标 `MessagesSquare`。
- 路径沿用 `/workspaces/console`，不新增页面。
- `createConsoleNavigation` 的 `viewPaths` 增加 `console`。
- 点「会话」进入 `/workspaces/console`；若 Provider 已有选中，URL 同步逻辑会立即补上
  `?node=&session=`。

### 6.2 激活规则

`isRouteActive` 改为显式匹配，不再用前缀把子路径全算给「项目」：

```ts
if (route === "console")
  return currentPath === "/workspaces/console";
if (route === "workspaces")
  return currentPath === "/workspaces"
      || (currentPath.startsWith("/workspaces/")
          && !currentPath.startsWith("/workspaces/console"));
```

其余路由保持「自身 + 子路径」。

### 6.3 会话入口

侧栏的会话行是唯一入口：任何页面点击都会设置选中并进入控制台。项目页、待处理页、
新建任务页、朗读提示条现有的 `consoleSessionPath` 深链仍然有效，由
`ControlConsole` 的 URL 同步接住。

## 7. 侧栏结构

```
┌──────────────────────────────┐
│ ◆ Lework  v0.18.11           │  品牌（不再放收起按钮）
│                              │
│ ✦ 新任务                     │  导航区
│ ▣ 会话                       │
│ ▤ 项目                       │
│ ◷ 定时任务                   │
│ ▥ 我的电脑                   │
│ ✓ 待处理                     │
│ ───────────────────────────  │  1px 分隔线（新）
│ 最近会话              ↻      │  会话区标题
│                              │
│ ▤ 演示              12       │  项目分组
│   修复登录           2 · 3m  │  会话行
│   迁移脚本              1h   │
│   查看全部                   │
│                              │
│ ⚙ 设置                       │  底部固定
│ 👤 账号                      │
└──────────────────────────────┘
```

### 7.1 品牌区

去掉右上角的收起按钮（`ChevronsLeft/Right` 与 `.lework-sidebar-toggle` 样式一并删除）。
品牌只负责标识，不再承担窗口控制。

### 7.2 导航区

新增「会话」。导航项之间保持现有间距，不做分组折叠。

### 7.3 会话区

- 容器顶部 1px 分隔线（`color-mix` 而不是 Tailwind `border`，PC 主题会把
  `border-*` 设成透明）。
- 标题由「会话」改为「最近会话」；嵌入 Shell 时隐藏「＋ 新任务」（导航已有）。
  独立渲染（窄屏内联）时保留「＋ 新任务」。
- 项目分组标题改为**不可点击**的标签；跳项目页只保留明确的「查看全部」。
  这消除了「点项目名导致整份列表消失」。
- 分组、最近条数、归档区、未读点、状态底色、待处理角标全部沿用
  `buildSidebarGroups` 与现有行组件。

### 7.4 底部

设置与账号位置不变。

## 8. 收起 / 展开

同一个控件、同一个位置：

- 新增 `SidebarToggleButton`（替换 `SidebarReopenButton`）：
  - Shell 挂载点不可用时返回 `null`；
  - 展开态显示 `PanelLeftClose`，无障碍名「收起侧栏」；
  - 收起态显示 `PanelLeftOpen`，无障碍名「展开侧栏」；
  - 点击调用 `SidebarSlot` 的 `toggle()`；标题提示 `Ctrl/⌘+B`。
- 渲染位置固定为内容标题栏最左：
  - `PageHeader`（项目、定时、电脑、待处理、设置、新建任务、项目文件）；
  - `SessionPanel` 的会话标题栏与「未选择会话」空态标题栏。
- 同一个位置在两种状态下都在，所以按钮不会在屏幕两端跳。
- `Shell` 的 `SidebarSlotProvider` 增加 `toggle`，`Ctrl/⌘+B` 不变。
- 移除 `LeftRail` 品牌行的收起按钮。

代价：侧栏展开时，收起入口从侧栏右上移到内容标题栏；靠 `Ctrl+B` 提示与图标自解释。
换来的是唯一且稳定的位置。

## 9. 事件与刷新

SSE 仍只有一条，从 `ControlConsole` 上移到 Provider：

- Provider 调用一次 `useControlEvents`，用 `useRef<Set<listener>>` 分发事件；
  `ControlConsole` 通过 `events.subscribe` 注册原来的处理函数，不重复建连接。
- Provider 自己只做与侧栏有关的刷新（250ms 合并）：
  - `node.*` → 节点列表；
  - `session.*` / overview 相关 → 会话列表 + overview；
  - `resync` → 全部；
  - SSE 重新连上 → 会话 + overview 对账。
- `resyncTick` 暴露给 `ControlConsole`，用于面板侧对账。
- 完成提示音、标题角标、消息/权限/表单事件处理仍留在 `ControlConsole`，行为不变。

手动「刷新会话」按钮调用 `refresh()`（会话 + overview + 项目 + 归档），面板自己的刷新
仍走原函数。

## 10. 各页面行为

| 页面 | 侧栏下半部 | 点会话 |
|---|---|---|
| 控制台 | 最近会话，当前项高亮 | 选中并更新 URL（replace） |
| 项目 / 项目文件 | 最近会话 | 进入控制台并选中（push） |
| 新建任务 | 最近会话 | 同上 |
| 定时任务 / 电脑 / 待处理 / 设置 | 最近会话 | 同上 |

`ControlConsole` 不再负责渲染桌面侧栏，只保留窄屏（`useIsMobile`）下的列表/面板切换；
列表数据来自 Provider。`ConsoleShell` 内的 bridge 在窄屏时不 portal，避免与内联列表重复。

## 11. 错误与边界

- 节点列表失败：侧栏仍显示导航，会话区显示错误；内容区顶部保留错误条。
- 项目列表失败：会话退化为「未分组」，不阻塞。
- 会话列表失败：侧栏显示「无法读取节点会话」，保留上一份快照。
- 选中会话所在节点离线：会话不在在线列表里 → 清空选中并按 5.4 处理。
- 没有会话：侧栏显示「还没有会话」；控制台空态保留「从左侧列表选择或新建」文案。
- localStorage 不可用或内容损坏：忽略持久化，不影响其余功能。

## 12. 最小完整改动清单

**app-ui**

1. `components/layout/route-active.ts`：`"console"`、项目不再吞控制台。
2. `components/layout/LeftRail.tsx`：加「会话」导航项；删品牌行收起按钮与 chevron 图标。
3. `components/layout/sidebar-slot.tsx`：context 增加 `toggle`。
4. `components/layout/Shell.tsx`：向 provider 传 `toggle`。
5. `styles/globals.css`：删 `.lework-sidebar-toggle`，加会话区分隔线样式。

**control-ui**

6. `console-app/workspace-provider.tsx`（新）：第 4 节的数据、选中状态机、SSE 分发。
7. `sessions/selection-storage.ts`（新）：localStorage 读写与校验，约 30 行。
8. `console-app/console-sidebar.tsx`（新）：把 `SessionSidebar` portal 进 Shell 挂载点。
9. `console-app/console-shell.tsx`：包 Provider、渲染 bridge、接收 `onOpenProject`。
10. `console-app/navigation.ts`：`AppNavigation` 增加 `replacePath`；`viewPaths.console`。
11. `console.tsx`：改为消费 Provider；删除节点/项目/会话/overview/归档/水位的本地状态
    与桌面 portal；保留消息、权限、表单、catalog、通知、窄屏切换。
12. `components/session-sidebar.tsx`：嵌入态标题「最近会话」、隐藏新任务、分组标题不可点、
    顶部 1px 分隔。
13. `components/sidebar-reopen-button.tsx` → `sidebar-toggle-button.tsx`：双向切换。
14. `components/page-header.tsx`、`components/session-panel.tsx`：改用新按钮（同一位置）。

**apps**

15. `web/components/LeworkShell.tsx`、`control-plane/app/(console)/layout.tsx`、
    `apps/desktop/src/renderer/src/App.tsx`：实现 `replacePath`。
16. `control-plane/app/(console)/layout.tsx`：`onOpenProject` 保持 `?project=` 形式；
    web/desktop 用默认 `workspacePath`。
17. 三个控制台页面：`ControlConsole` 只保留 `initialNodeID`/`initialSessionID`，
    删除 `onNewTask`/`onOpenProject`。

## 13. 测试计划

单元/组件（RED → GREEN）：

- `route-active.test.ts`：`/workspaces/console` 只激活「会话」；`/workspaces/p1` 只激活「项目」。
- `LeftRail.test.tsx`：导航包含「会话」；品牌行没有收起按钮。
- `sidebar-slot.test.tsx`：`toggle` 在收起/展开两种状态都能翻转。
- `sidebar-toggle-button.test.tsx`：两种状态都渲染，图标与 aria-label 正确。
- `session-sidebar.test.tsx`：嵌入态无「＋ 新任务」、标题为「最近会话」、项目名不是按钮、
  「查看全部」仍可跳转。
- `workspace-provider.test.tsx`（新）：
  - URL 选中优先于持久化选中；
  - 无效持久化被丢弃；
  - 裸控制台路径保留上次选中；
  - 控制台无选中时自动选最近一条且只发生一次；
  - 控制台内选中走 `replacePath`，其它页面走 `goToPath`；
  - 节点/会话事件触发合并刷新；
  - 归档切换更新行标记。
- `console.test.tsx`：包一层 Provider 后，原有消息、权限、表单、窄屏用例保持通过；
  删除已迁出的桌面 portal 用例（改由 console-shell/bridge 覆盖）。
- `console-shell.test.tsx`：非控制台路由下侧栏仍渲染最近会话；窄屏不 portal。

宿主机型：`apps/desktop/src/renderer/src/__tests__/routes.test.tsx` 里 `ConsoleShell` 是
桩，保持；桌面 `replacePath` 用一个轻量测试或无测试（仅路由 API 调用）。

全量检查沿用仓库命令：`pnpm -r typecheck && pnpm -r test && pnpm --filter @lework/control-plane build`。

## 14. 手工验收

在 1280 / 1024 / 900 / 375 四个宽度各走一遍：

1. 任一页面侧栏都能看到「最近会话」，不是空白。
2. 点任意会话 → 进入控制台、该行高亮、URL 出现 `?node=&session=`。
3. 刷新控制台 → 仍是同一个会话；从项目页点「会话」→ 回到上次会话。
4. 在控制台点不同会话 → 地址栏替换但后退不被每个会话塞满。
5. 导航高亮与侧栏内容一致：控制台高亮「会话」，项目页高亮「项目」。
6. 收起/展开按钮始终在内容标题栏最左，不跳位；`Ctrl/⌘+B` 同步。
7. 点项目分组名不再跳页；点「查看全部」才进项目页。
8. 「新任务」只出现一次。
9. 归档一个会话后侧栏排序变化；未读点点击后消失。
10. 375 宽控制台仍是列表/会话切换，不出现两份列表。

## 15. 风险与延后

- **离线节点会话**：控制台改为从「在线节点会话」派生，离线节点的历史会话不再显示
  （侧栏本来就不显示）。若后续需要，单独补离线快照。
- **Provider 重渲染面**：数据变化会重渲染 Shell 子树。context value 需要 memo；
  仍可能比现在多一次渲染，先按实际体感再优化。
- **URL 写入竞态**：Next `router.replace` 与本地状态可能短暂不同步；用一个
  `lastWrittenPath` ref 防循环，验收时重点看第 3、4 条。
- **测试改写面**：`console.test.tsx` 需要 Provider 包装，属于预期改动，不新增测试框架。
- 768–1023 抽屉、导航组折叠、窄屏浏览器旧行为仍延后，不在本设计内。

## 16. 实施顺序

1. app-ui：路由激活、会话入口、`toggle`、分隔线。
2. control-ui：Provider + 选中状态机 + 测试。
3. control-ui：ConsoleShell bridge、`ControlConsole` 瘦身、侧栏与按钮改造。
4. 宿主：`replacePath`、控制台页清理。
5. 全量 typecheck/test/build，按第 14 节手工走查。
