export type AppRoute = "chat" | "workspaces" | "schedules" | "nodes" | "pending" | "settings";

/**
 * 一级入口的激活判断：入口自身的路径及其子路由都算激活。
 *
 * 根路径直接渲染新任务页，没有服务端 redirect，所以它也属于 chat；
 * 否则刷新首页时菜单栏没有任何高亮。
 */
export function isRouteActive(currentPath: string | undefined, route: AppRoute): boolean {
	if (!currentPath) return false;
	if (route === "chat" && currentPath === "/") return true;
	const basePath = `/${route}`;
	return currentPath === basePath || currentPath.startsWith(`${basePath}/`);
}
