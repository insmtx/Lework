import type { ProjectSummary } from "./types";

export type ProjectStatusFilter = "all" | "online" | "offline";

export interface ProjectFilter {
	query: string;
	status: ProjectStatusFilter;
	nodeID: string | null;
}

function projectDisplayName(project: Pick<ProjectSummary, "canonical" | "alias">): string {
	const alias = project.alias?.trim();
	if (alias) return alias;
	const segments = project.canonical.replace(/\/+$/, "").split("/");
	return segments[segments.length - 1] || project.canonical;
}

function isOnline(project: ProjectSummary): boolean {
	return project.nodes.some((node) => node.online);
}

/** filterProjects 按搜索词、在线状态与节点过滤项目；空查询与 all 不过滤。 */
export function filterProjects(
	projects: ProjectSummary[],
	filter: ProjectFilter,
): ProjectSummary[] {
	const needle = filter.query.trim().toLowerCase();
	return projects.filter((project) => {
		if (filter.status === "online" && !isOnline(project)) return false;
		if (filter.status === "offline" && isOnline(project)) return false;
		if (filter.nodeID && !project.nodes.some((node) => node.node_id === filter.nodeID)) {
			return false;
		}
		if (!needle) return true;
		const haystack = [
			projectDisplayName(project),
			project.canonical,
			project.activity?.recent_title ?? "",
		]
			.join(" ")
			.toLowerCase();
		return haystack.includes(needle);
	});
}
