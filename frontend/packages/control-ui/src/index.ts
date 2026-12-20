/**
 * @lework/control-ui 是 OpenCode 控制面会话界面的共享实现。
 *
 * apps/control-plane（同源内嵌）与 apps/web（Next rewrite 代理）都通过
 * `ControlApiProvider` 注入自己的 API 客户端、SSE 地址与 PTY 地址，组件本身
 * 不依赖任何宿主环境。`ConsoleShell` 负责组合这两层。
 */

export { ControlAccountMenu } from "./components/control-account-menu";
export { ControlAuthGate } from "./components/control-auth-gate";
export { ControlServerAddressDialog } from "./components/control-server-address-dialog";
export { Conversation } from "./components/conversation";
export { DiffView } from "./components/diff-view";
export { FileBrowser } from "./components/file-browser";
export { FormCard } from "./components/form-card";
export { PageHeader } from "./components/page-header";
export { PermissionCard } from "./components/permission-card";
export { SessionPanel } from "./components/session-panel";
export { SessionSidebar } from "./components/session-sidebar";
export { SpeechIndicator } from "./components/speech-indicator";
export { TerminalPanel } from "./components/terminal-panel";
export { RawJson } from "./components/tool-call/raw-json";
export { SubagentDialog } from "./components/tool-call/subagent-dialog";
export { ToolBlocks } from "./components/tool-call/tool-blocks";
export { ToolCard, ToolCardList } from "./components/tool-call/tool-card";
export { ControlConsole, type ControlConsoleProps } from "./console";
export { ConsoleShell } from "./console-app/console-shell";
export { CommandsView } from "./console-app/control-plane/commands-view";
export { ControlSettingsView } from "./console-app/control-plane/control-settings-view";
export { ModelsView } from "./console-app/control-plane/models-view";
export { NewTaskView } from "./console-app/control-plane/new-task-view";
export { NodesView } from "./console-app/control-plane/nodes-view";
export { PendingView } from "./console-app/control-plane/pending-view";
export { ProjectFilesView } from "./console-app/control-plane/project-files-view";
export { ProjectView } from "./console-app/control-plane/project-view";
export { SchedulesView } from "./console-app/control-plane/schedules-view";
export { UsageView } from "./console-app/control-plane/usage-view";
export { WorkspacesView } from "./console-app/control-plane/workspaces-view";
export { createConsoleNavigation } from "./console-app/navigation";
export * from "./console-app/routes";
export {
	ConsoleWorkspaceProvider,
	useConsoleWorkspace,
} from "./console-app/workspace-provider";
export {
	type ControlApiContextValue,
	ControlApiProvider,
	defaultPtyUrl,
	useControlApi,
} from "./context";
export { type DiffRow, parsePatch } from "./diff";
export type { NodeColorStyle, NodeColorToken } from "./node-colors";
export { NODE_COLOR_STYLES, NODE_COLOR_TOKENS, nodeColorStyle } from "./node-colors";
export { ThemeProvider, useThemeMode } from "./theme/theme-context";
export * from "./types";
export { useControlEvents } from "./use-control-events";
