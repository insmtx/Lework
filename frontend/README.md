# Lework Frontend

`frontend/` 是基于 pnpm + Turborepo 的 monorepo，包含两个应用入口（移动端、浏览器控制面）与一组共享包。

## 项目结构

```
frontend/
├── apps/
│   ├── mobile/                  # @lework/mobile — Expo + React Native，一等公民
│   │   ├── app/                 # expo-router 页面
│   │   ├── src/                 # 组件、主题、状态、更新检查
│   │   └── scripts/             # 资源/音效生成脚本
│   └── control-plane/           # @lework/control-plane — Next.js 浏览器控制台
│       ├── app/                 # App Router：(console) 路由组
│       │   ├── (console)/chat/        # 新任务
│       │   ├── (console)/workspaces/  # 项目与会话控制台
│       │   ├── (console)/nodes/       # 我的电脑
│       │   ├── (console)/pending/     # 待处理
│       │   └── (console)/settings/    # 设置
│       ├── next.config.ts       # 生产环境 static export
│       └── globals.css          # 样式入口（导入 @lework/styles + @source）
│
├── packages/                    # 共享包
│   ├── api/                     # @lework/api — 控制面 HTTP/SSE 客户端与协议类型
│   ├── control-ui/              # @lework/control-ui — 控制面会话界面（壳、会话、审批、Diff、文件、终端）
│   ├── app-ui/                  # @lework/app-ui — 页面级业务组件与 LeftRail/Shell
│   ├── ui/                      # @lework/ui — shadcn 基础组件、hooks、请求/SSE 工具
│   ├── store/                   # @lework/store — Zustand 状态、布局偏好、客户端版本探测
│   ├── tool-view/               # @lework/tool-view — 工具调用结果渲染
│   ├── design-tokens/           # @lework/design-tokens — 颜色/圆角/阴影 token（移动端与 Web 同源）
│   ├── styles/                  # @lework/styles — 全局 CSS 入口与 @source 扫描
│   ├── tsconfig/                # @lework/tsconfig — 共享 TS 配置
│   └── biome/                   # @lework/biome — 共享 lint 配置
│
├── pnpm-workspace.yaml          # workspace 定义 + catalog 版本管理
├── turbo.json                   # build/dev/typecheck/test/lint 任务图
└── package.json                 # 根脚本
```

## 包说明

| 包名 | 位置 | 技术栈 | 用途 |
|------|------|--------|------|
| `@lework/mobile` | `apps/mobile` | Expo + React Native | 移动端应用 |
| `@lework/control-plane` | `apps/control-plane` | Next.js 16 + React 19 + TailwindCSS 4 | 浏览器控制台，构建产物内嵌进 Go 二进制 |
| `@lework/control-ui` | `packages/control-ui` | React 19 | 控制面会话界面 |
| `@lework/app-ui` | `packages/app-ui` | React 19 + TailwindCSS 4 | 页面级业务组件与外壳 |
| `@lework/api` | `packages/api` | TypeScript | 控制面 API 客户端 |
| `@lework/store` | `packages/store` | Zustand 5 | 共享状态与持久化 |
| `@lework/ui` | `packages/ui` | React 19 + @base-ui/react + CVA | 基础 UI 组件库 |
| `@lework/tool-view` | `packages/tool-view` | React 19 | 工具调用渲染 |
| `@lework/design-tokens` | `packages/design-tokens` | CSS 变量 / TS 常量 | 设计 token 真相源 |
| `@lework/styles` | `packages/styles` | TailwindCSS 4 | 全局样式入口 |

## 本地开发

### 前置要求

- **Node.js** 22（CI 版本）
- **pnpm** 10（`package.json` 锁定 `pnpm@10.28.2`）

### 安装依赖

```bash
cd frontend
pnpm install --frozen-lockfile --ignore-scripts
```

### 启动开发

```bash
# 浏览器控制台（默认 3006 端口）
pnpm dev:control-plane

# 移动端（Expo）
pnpm --filter @lework/mobile start
```

API 基址默认是 `http://localhost:8080/v1`（见 `packages/store/api/config.ts`）。改地址用应用目录下的
`.env.local`，不要改源码里的默认值：

```bash
# apps/control-plane/.env.local
NEXT_PUBLIC_LEWORK_API_BASE_URL=http://192.144.198.60:8787/v1
```

### 构建

```bash
# 全部 workspace
pnpm build

# 浏览器控制台（生产为 static export，产物在 apps/control-plane/out/）
pnpm build:control-plane
```

`make build` 在仓库根目录会把它复制进 `backend/internal/controlplane/webui/dist/` 并编译二进制。

### 其他命令

```bash
pnpm typecheck        # turbo 全量类型检查（CI 也用 pnpm -r typecheck）
pnpm test             # turbo 全量测试
pnpm lint             # Biome
pnpm clean            # 清理构建产物
```

### 添加 UI 组件

```bash
pnpm ui:add           # shadcn CLI，写入 @lework/ui
```

新增组件后需在 `packages/ui/package.json` 的 `exports` 中补导出路径。

## 依赖版本管理

`pnpm-workspace.yaml` 的 `catalog` 统一管理核心依赖版本（React 19.2.3、TypeScript ^5.9.3、TailwindCSS ^4、Vitest ^4.1.0 等），子包用 `catalog:` 引用，避免版本漂移。

## 架构说明

### 共享策略

两个应用共用 `@lework/design-tokens`（颜色/圆角/阴影真相源）与 `@lework/ui` 基础组件；浏览器控制面再往上是 `@lework/api`、`@lework/store`、`@lework/control-ui`、`@lework/app-ui`。移动端是 React Native，**不复用** DOM 组件，但主题数值与 token 必须同源。

### 路由

控制面用 Next.js App Router：`apps/control-plane/app/(console)/` 下每个目录对应一个入口（`chat`、`workspaces`、`nodes`、`pending`、`settings`）。共享页面组件放 `packages/control-ui` 或 `packages/app-ui`，Next 专属适配（`usePathname` / `useRouter`）留在这个 app 里。

新增页面：先在 `app/(console)/` 加目录与 `page.tsx`，再在 `app/(console)/layout.tsx` 的导航里接上，最后把页面主体写成共享包里的组件并补测试。

### 共享包职责边界

- `@lework/control-ui`：控制面会话界面（壳、会话列表、消息、审批、Diff、文件、终端、SSE）。通过 `ControlApiProvider` 注入 API 客户端与传输地址，不直接依赖 Next 路由。
- `@lework/app-ui`：页面级业务组件与外壳（`Shell`、`LeftRail`），可依赖 `@lework/ui` 与 `@lework/store`。
- `@lework/api`：控制面 HTTP/SSE 客户端与协议类型，不依赖 React。
- `@lework/ui`：基础原语、hooks、请求/SSE/WebSocket 工具与设计系统样式。
- `@lework/store`：共享状态、领域类型、持久化偏好；不要往里塞可视组件。

### Next.js 转译配置

控制面显式列出需要转译的 workspace 包（它们直接导出 TypeScript 源码）：

```ts
// apps/control-plane/next.config.ts
transpilePackages: [
  "@lework/ui", "@lework/api", "@lework/tool-view",
  "@lework/control-ui", "@lework/app-ui", "@lework/store",
],
```

`@lework/styles` 是 CSS-only 包，通过 `exports["./globals.css"].style` 暴露入口，不需要加入 `transpilePackages`。

### TailwindCSS 扫描共享包

TailwindCSS 4 用 CSS `@source` 声明扫描范围。共享包由 `@lework/styles/globals.css` 统一扫描，应用只保留最薄的入口：

```css
/* apps/control-plane/app/globals.css */
@import "@lework/styles/globals.css";

@source "./**/*.{ts,tsx}";
@source "../../../packages/control-ui/src/**/*.{ts,tsx}";
```

新增需要 Tailwind 扫描的共享包时，优先在 `packages/styles/globals.css` 里补 `@source`。
