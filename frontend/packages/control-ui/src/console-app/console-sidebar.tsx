"use client";

import { useSidebarSlot } from "@lework/app-ui/sidebar-slot";
import { useIsMobile } from "@lework/ui/hooks/use-mobile";
import { createPortal } from "react-dom";
import { SessionSidebar } from "../components/session-sidebar";
import { useConsoleWorkspace } from "./workspace-provider";

/**
 * ConsoleSessionSidebar 把 Provider 数据组装成会话列表。
 *
 * 桌面侧栏与窄屏内联列表共用同一份调用，避免两处各写一遍 props。
 */
export function ConsoleSessionSidebar({
	embedded = true,
	onSelectSession,
}: {
	embedded?: boolean;
	onSelectSession?: (nodeID: string, sessionID: string) => void;
}) {
	const workspace = useConsoleWorkspace();
	return (
		<SessionSidebar
			projects={workspace.projects}
			sessions={workspace.sessions}
			nodes={workspace.nodes}
			selectedNodeID={workspace.selection?.nodeID ?? null}
			selectedSessionID={workspace.selection?.sessionID ?? null}
			onSelectSession={onSelectSession ?? workspace.selectSession}
			onNewTask={workspace.openNewTask}
			onOpenProject={workspace.openProject}
			loading={workspace.loading.sessions}
			error={workspace.errors.sessions}
			stateOf={workspace.stateOf}
			pendingOf={workspace.pendingOf}
			archivedOf={workspace.archivedOf}
			markedArchivedOf={workspace.markedArchivedOf}
			unreadOf={workspace.unreadOf}
			onToggleArchived={workspace.toggleArchived}
			onRefresh={workspace.refresh}
			embedded={embedded}
		/>
	);
}

/**
 * 桌面侧栏桥：Shell 的挂载点存在时把会话列表 portal 进去。
 *
 * 窄屏不 portal，避免和 ControlConsole 的单栏切换重复渲染。
 */
export function ConsoleSidebarBridge() {
	const { available, element } = useSidebarSlot();
	const isMobile = useIsMobile();

	if (!available || !element || isMobile) return null;
	return createPortal(<ConsoleSessionSidebar />, element);
}
