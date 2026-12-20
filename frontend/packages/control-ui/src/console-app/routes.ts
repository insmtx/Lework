/**
 * 控制台路由的唯一事实来源。
 *
 * Web 的文件路由与桌面的 react-router 声明都从这里取路径，避免两份路由
 * 各自漂移；动态段统一走下面的构造函数，保证 URL 编码一致。
 */
export const consoleRoutes = {
	chat: "/chat",
	workspaces: "/workspaces",
	workspacesConsole: "/workspaces/console",
	schedules: "/schedules",
	usage: "/usage",
	nodes: "/nodes",
	nodeCommands: "/nodes/commands",
	nodeModels: "/nodes/models",
	pending: "/pending",
	settings: "/settings",
} as const;

export type ConsoleRouteKey = keyof typeof consoleRoutes;

export function workspacePath(key: string): string {
	return `${consoleRoutes.workspaces}/${encodeURIComponent(key)}`;
}

export function nodeModelsPath(id: string): string {
	return `${consoleRoutes.nodeModels}?node=${encodeURIComponent(id)}`;
}

export function nodeCommandsPath(id?: string): string {
	if (!id) return consoleRoutes.nodeCommands;
	return `${consoleRoutes.nodeCommands}?node=${encodeURIComponent(id)}`;
}
export function workspaceFilesPath(key: string): string {
	return `${workspacePath(key)}/files`;
}

export function consoleSessionPath(nodeID: string, sessionID: string): string {
	return `${consoleRoutes.workspacesConsole}?node=${encodeURIComponent(nodeID)}&session=${encodeURIComponent(sessionID)}`;
}
