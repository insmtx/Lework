import type { AppNavigation } from "@lework/app-ui";
import { consoleRoutes } from "./routes";

/**
 * createConsoleNavigation 把宿主的路由能力收敛成 AppNavigation。
 *
 * 侧栏只负责发出「去哪个页面」，Web 传 Next 的 push、桌面传 react-router 的
 * navigate，页面路径统一来自 routes.ts，宿主之间不再各写一份映射。
 */
export function createConsoleNavigation(input: {
	pathname: string;
	push: (path: string) => void;
	replace?: (path: string) => void;
}): AppNavigation {
	const push = input.push;

	return {
		currentPath: input.pathname,
		goToRoute(route) {
			push(viewPaths[route]);
		},
		goToPath(path) {
			push(path);
		},
		replacePath: input.replace,
	};
}

const viewPaths = {
	chat: consoleRoutes.chat,
	console: consoleRoutes.workspacesConsole,
	workspaces: consoleRoutes.workspaces,
	schedules: consoleRoutes.schedules,
	nodes: consoleRoutes.nodes,
	models: consoleRoutes.models,
	pending: consoleRoutes.pending,
	settings: consoleRoutes.settings,
} satisfies Record<Parameters<AppNavigation["goToRoute"]>[0], string>;
