import type { ProjectSummary } from "./types";

export type ProjectStatusFilter = "all" | "online" | "offline";

export interface ProjectFilter {
	query: string;
	status: ProjectStatusFilter;
	nodeID: string | null;
}

function isWindowsPath(value: string): boolean {
	return /^[A-Za-z]:[\\/]/.test(value) || value.startsWith("\\\\");
}

function normalizeDir(value: string, windows: boolean): string {
	let normalized = windows ? value.replace(/\\/g, "/").toLowerCase() : value;
	while (normalized.length > 1 && normalized.endsWith("/")) {
		normalized = normalized.slice(0, -1);
	}
	return normalized;
}

/** projectDisplayName 优先用用户别名，否则按路径所属平台取 canonical 最后一段。 */
export function projectDisplayName(project: { canonical: string; alias?: string }): string {
	const alias = project.alias?.trim();
	if (alias) return alias;
	const canonical = project.canonical;
	const segments = isWindowsPath(canonical)
		? canonical.replace(/[\\/]+$/, "").split(/[\\/]/)
		: canonical.replace(/\/+$/, "").split("/");
	return segments[segments.length - 1] || canonical;
}

/** isPathPrefix 按路径所属平台的分隔符与大小写规则判断目录前缀。 */
export function isPathPrefix(prefix: string, path: string): boolean {
	const windows = isWindowsPath(prefix) || isWindowsPath(path);
	const parent = normalizeDir(prefix, windows);
	const target = normalizeDir(path, windows);
	if (parent === "/") return target.startsWith("/");
	return target === parent || target.startsWith(`${parent}/`);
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
