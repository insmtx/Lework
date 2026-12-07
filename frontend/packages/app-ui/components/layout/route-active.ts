export type AppRoute =
	| "chat"
	| "console"
	| "workspaces"
	| "schedules"
	| "nodes"
	| "models"
	| "pending"
	| "settings";

/**
 * 一级入口的激活判断：入口自身的路径及其子路径都算激活。
 *
 * 根路径直接渲染新任务页，没有服务端 redirect，所以它也属于 chat；
 * 否则刷新首页时菜单栏没有任何高亮。「项目」必须让出控制台路径，
 * 否则侧栏高亮「项目」却在下面显示会话列表。
 */
export function isRouteActive(currentPath: string | undefined, route: AppRoute): boolean {
	if (!currentPath) return false;
	if (route === "chat" && currentPath === "/") return true;
	if (route === "console") return currentPath === "/workspaces/console";
	if (route === "workspaces") {
		return (
			currentPath === "/workspaces" ||
			(currentPath.startsWith("/workspaces/") && !currentPath.startsWith("/workspaces/console"))
		);
	}
	const basePath = `/${route}`;
	return currentPath === basePath || currentPath.startsWith(`${basePath}/`);
}
