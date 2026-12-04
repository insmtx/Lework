# 朗读全局提示条设计

## 背景与目标

朗读（TTS）已经是一个全局单例：`frontend/packages/api/src/speech.ts` 里的
`createSpeechReader` 保存唯一的朗读目标。移动端与网页端各自建了一个实例
（`apps/mobile/src/speech/use-speech.ts`、`packages/control-ui/src/use-speech.ts`），
所以用户切到别的页面后，朗读会继续播放，但页面上没有任何停止入口，只能回到
原文页去找那个朗读按钮。

目标：

- 朗读进行中、且用户不在原文所在视图时，在屏幕底部显示一条全局提示：
  `🔊 正在朗读 · <来源>  [停止]`。
- 点“停止”立即停；读完自动消失。
- 点条身回到原文：消息回到对应会话，文件回到文件预览。
- 移动端与网页端都要有。

非目标：

- 暂停/继续、进度条、播放队列（保持现有“读完即停、不自动重播”的行为）。
- 跨设备同步朗读状态。
- 精确滚动到正在朗读的那条消息。

## 现状

- `SpeechReader` 已有 `toggle` / `sync` / `stop` / `activeKey` / `subscribe`，
  宿主只需要再加一个“来源”描述。
- 朗读入口共 4 处：移动端 `session/message-row.tsx`、移动端 `app/file/[node].tsx`、
  网页 `control-ui/components/conversation.tsx`、网页 `control-ui/components/file-preview.tsx`。
- 移动端每个会话、每个文件都有独立路由，可以用 pathname 判断是否还在原文视图。
- 网页控制台所有会话共用一个 URL（`/workspaces/console`），切会话、切
  “对话/文件” tab 都不改 URL；但被切走的内容组件会卸载。因此网页端用
  “朗读来源组件是否仍挂载”判断是否还在原文视图。

## 方案选择

**A. 全局常显**：只要在朗读就显示。代码最少，但停在原文页时会与页内朗读按钮重复。

**B. 离开原文才显示（已选）**：网页端按来源组件挂载状态判断，移动端按路由判断。
比 A 多约 20–30 行，换来符合“原文页不重复提示”的要求。

## 设计

### 共享：给朗读目标加来源

`@lework/api` 的 `SpeechTarget` 增加可选的 `source`：

```ts
export interface SpeechSource {
  /** 点提示条要跳回的地址。 */
  href: string;
  /** 提示条上的来源文案，如“会话回复”“docs/plan.md”。 */
  label: string;
  /** 宿主判断“是否还在原文视图”的标识；网页端不需要。 */
  view?: string;
}
```

`SpeechReader` 在 `start()` 时保存 `source`，在 `finish()` / `stop()` 时清空，
新增 `activeSource(): SpeechSource | null`。订阅回调保持 `(key) => void` 不变。

### 网页端（control-ui + control-plane）

- `use-speech.ts` 新增 `useActiveSpeech()`：订阅 `reader`，返回当前
  `{ source, stop }`。
- 同一文件里维护一个模块级的“可见来源计数”：
  - `useSpeech` 在 `activeKey === target.key` 时挂载一个 effect，进入时 +1、
    卸载时 -1；
  - `useSpeechSourceVisible()` 用 `useSyncExternalStore` 暴露“是否有来源正显示在屏上”。
  - 切会话、切 tab、关掉文件预览都会让来源组件卸载，计数归零，提示条出现。
- 新组件 `components/speech-indicator.tsx`：`source` 为空或来源可见时不渲染；
  否则固定在视口底部，显示 `正在朗读 · label` 与“停止”按钮。条身点击调用
  `onOpen(source.href)`，停止调用 `reader.stop()`。
- 挂载点：`apps/control-plane/app/(console)/layout.tsx`，放在 `ConsoleShell`
  同级、`ThemeProvider` 内，传入 `onOpen={(href) => router.push(href)}`。
- 来源信息：
  - 会话回复：`Conversation` 增加 `nodeID` 属性（`SessionPanel` 传入），
    `href = consoleSessionPath(nodeID, sessionID)`，`label = "会话回复"`。
  - 文件预览：`FileBrowser` 已经把 `nodeID` / `sessionID` / 文件路径传给
    `FilePreview`，用它们拼同一个会话地址，`label = 文件名`。

### 移动端

- `use-speech.ts` 用 `expo-router` 的 `usePathname()` 在 `toggle` 时把
  `source.view` 填成当前 pathname；新增 `useActiveSpeech()`。
- 新组件 `src/speech/speech-indicator.tsx`：
  - `source` 为空，或 `source.view === usePathname()` 时不渲染；
  - 底部悬浮条，条身 `router.navigate(source.href)`，停止按钮 `reader.stop()`。
- 挂载点：`src/ui/app-shell.tsx` 的 `AppShell` 末尾（所有页面共享）。
- 来源信息：
  - 消息：`href = sessionRoute(nodeID, sessionID)`，`label = "会话回复"`。
  - 文件：`href = fileRoute(nodeID, directory, path)`，`label = fileName(path)`。

### 行为细节

- 切换到另一条朗读目标时，提示条按新来源重新计算，不叠加。
- 朗读结束或被停止时 `source` 清空，提示条立即消失。
- 只在有来源描述时显示；设置页试听等没有来源的朗读不显示提示条。

### 已知边界（代码里以 `shortcut:` 注释标出）

- 网页端停在原文会话页时把消息滚出屏幕，提示条仍隐藏（组件还挂着）。
- 网页端文件预览“跳回”落在该会话的对话 tab，不重新打开文件；文件深链参数
  目前没有，先不扩。
- 移动端在同一节点的文件页里换一个文件，pathname 不变，提示条仍隐藏。

## 测试

- `packages/api/src/speech.test.ts`：`source` 在开始后可读、停止/读完清空、
  切换目标时替换。
- 新增 `control-ui` 的可见来源计数测试：进入/离开成对增减，计数归零后订阅者收到通知。
- 其余为路由比较与渲染分支，逻辑只有一行，不单独加测试。

## 影响文件

- `frontend/packages/api/src/speech.ts`（+ 测试）
- `frontend/packages/control-ui/src/use-speech.ts`
- `frontend/packages/control-ui/src/components/speech-indicator.tsx`（新）
- `frontend/packages/control-ui/src/speech-visibility.ts`（新，可见来源计数）
- `frontend/packages/control-ui/src/components/conversation.tsx`
- `frontend/packages/control-ui/src/components/session-panel.tsx`
- `frontend/packages/control-ui/src/components/file-browser.tsx`
- `frontend/packages/control-ui/src/components/file-preview.tsx`
- `frontend/packages/control-ui/src/index.ts`
- `frontend/apps/control-plane/app/(console)/layout.tsx`
- `frontend/apps/mobile/src/speech/use-speech.ts`
- `frontend/apps/mobile/src/speech/speech-indicator.tsx`（新）
- `frontend/apps/mobile/src/ui/app-shell.tsx`
- `frontend/apps/mobile/src/session/message-row.tsx`
- `frontend/apps/mobile/app/file/[node].tsx`
