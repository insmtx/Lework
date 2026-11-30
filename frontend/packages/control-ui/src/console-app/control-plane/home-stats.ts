import type { NodeView, OverviewNode, ProjectSummary } from "../../types";

export interface HomeStats {
	online: number;
	totalNodes: number;
	projects: number;
	pending: number;
	running: number;
}

/**
 * homeStats 只汇总首页要看的四个数，口径与页面文案一致：
 * 待处理只算会话级审批/表单，运行中只算 state === "running"。
 */
export function homeStats(
	nodes: NodeView[],
	projects: ProjectSummary[],
	overview: OverviewNode[],
): HomeStats {
	let pending = 0;
	let running = 0;
	for (const node of overview) {
		for (const session of node.sessions) {
			pending += session.pending_permissions + (session.pending_forms ?? 0);
			if (session.state === "running") running += 1;
		}
	}
	return {
		online: nodes.filter((node) => node.connected).length,
		totalNodes: nodes.length,
		projects: projects.length,
		pending,
		running,
	};
}
