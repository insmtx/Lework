import type { NodeView, ProjectSummary, Session } from "../types";

/** SessionRef 是一条会话及其所在节点，节点是会话身份的一部分。 */
export interface SessionRef {
	nodeID: string;
	session: Session;
}

/** projectDisplayName 优先用用户别名，否则取 canonical 的最后一段。 */
export function projectDisplayName(project: Pick<ProjectSummary, "canonical" | "alias">): string {
	const alias = project.alias?.trim();
	if (alias) return alias;
	const segments = project.canonical.replace(/\/+$/, "").split("/");
	return segments[segments.length - 1] || project.canonical;
}

/**
 * projectDirectoryOnNode 返回项目在指定节点上的检出路径。
 *
 * 同一 git 项目 id 相同，但两台机器上的 checkout 路径可能不同；节点没上报
 * 路径时退回顶层 canonical，兼容老控制面。
 */
export function projectDirectoryOnNode(project: ProjectSummary, nodeID: string): string {
	const node = project.nodes.find((item) => item.node_id === nodeID);
	const canonical = node?.canonical?.trim();
	return canonical ? canonical : project.canonical;
}

/** projectsOnNode 列出某个节点上的项目，保持服务端给出的活动时间顺序。 */
export function projectsOnNode(projects: ProjectSummary[], nodeID: string): ProjectSummary[] {
	return projects.filter((project) => project.nodes.some((node) => node.node_id === nodeID));
}

/**
 * nodeCanCreateSession 判断节点能否接收新任务。
 *
 * 能力列表为空表示旧 agent 没上报，按「可能支持」处理；离线节点一律不可选。
 */
export function nodeCanCreateSession(
	node: Pick<NodeView, "connected"> & { capabilities?: NodeView["capabilities"] },
): boolean {
	if (!node.connected) return false;
	if (!node.capabilities || node.capabilities.length === 0) return true;
	return node.capabilities.includes("session.create");
}

/** isPathPrefix 判断 prefix 是否是 path 的目录前缀，按 / 分段避免 /w/rep 匹配 /w/repo。 */
export function isPathPrefix(prefix: string, path: string): boolean {
	const clean = (value: string) => value.replace(/\/+$/, "") || "/";
	const parent = clean(prefix);
	const target = clean(path);
	if (parent === "/") return target.startsWith("/");
	return target === parent || target.startsWith(`${parent}/`);
}

/**
 * sessionMatchesProject 判断会话是否属于某个项目。
 *
 * 普通项目按 projectID 归属；OpenCode 把所有无提交仓库都报成 "global"，
 * 因此 global 项目还要用目录前缀区分，不能只比 id。
 */
export function sessionMatchesProject(
	session: Session,
	projectKey: string,
	canonical: string,
): boolean {
	const directory = session.directory ?? "";
	if (session.project_key && session.project_key === projectKey) return true;
	if (!session.projectID) return isPathPrefix(canonical, directory);
	if (projectKey.startsWith("global:")) {
		return session.projectID === "global" && isPathPrefix(canonical, directory);
	}
	return session.projectID === projectKey;
}

/**
 * findProjectForSession 反查会话属于哪个聚合项目，取最深匹配。
 *
 * 传入 nodeID 时只看该节点上的项目，避免把别的机器上的同名目录算进来。
 * OpenCode 会为同一目录保留多个 project id（仓库重建、根提交改写后旧记录
 * 仍在），而项目列表按 canonical 去重只留一个；projectID 没命中时按目录前缀
 * 兜底，否则这些会话会掉进「未分组」。global 项目本来就靠目录区分。
 */
export function findProjectForSession(
	session: Session,
	projects: ProjectSummary[],
	nodeID?: string,
): ProjectSummary | null {
	const candidates = nodeID ? projectsOnNode(projects, nodeID) : projects;
	if (session.project_key) {
		// 服务端已解析归属：命中现有卡就用它，对不上再退回旧的 projectID/目录逻辑。
		const exact = candidates.find((project) => project.key === session.project_key);
		if (exact) return exact;
	}
	let best: ProjectSummary | null = null;
	for (const project of candidates) {
		if (!sessionMatchesProject(session, project.key, project.canonical)) continue;
		if (!best || project.canonical.length > best.canonical.length) best = project;
	}
	if (best) return best;

	const directory = session.directory ?? "";
	if (!directory) return null;
	for (const project of candidates) {
		if (!isPathPrefix(project.canonical, directory)) continue;
		if (!best || project.canonical.length > best.canonical.length) best = project;
	}
	return best;
}

/**
 * sortSessionsByActivity 按会话活动时间倒序，缺失或非法时间排末尾。
 *
 * 时间相同保持原有顺序，避免列表在两次刷新之间跳动。归档会话整体排到
 * 未归档之后：sort 稳定，所以两个分区内部仍按活动时间排，不会让归档项
 * 因为时间新而插队。
 */
export function sortSessionsByActivity<T extends { session: Session }>(
	refs: T[],
	isArchived?: (ref: T) => boolean,
): T[] {
	const timeOf = (ref: T) => Date.parse(ref.session.updatedAt ?? "");
	return [...refs].sort((left, right) => {
		const leftArchived = isArchived?.(left) ?? false;
		const rightArchived = isArchived?.(right) ?? false;
		if (leftArchived !== rightArchived) return leftArchived ? 1 : -1;
		const leftTime = timeOf(left);
		const rightTime = timeOf(right);
		const leftValid = !Number.isNaN(leftTime);
		const rightValid = !Number.isNaN(rightTime);
		if (!leftValid || !rightValid) {
			if (leftValid === rightValid) return 0;
			return leftValid ? -1 : 1;
		}
		return rightTime - leftTime;
	});
}

/**
 * resolveDefaultProject 解析目录所在的最深项目，只在项目出现在该节点时参与；
 * 没有匹配返回 null，让界面退回「我的目录」。
 */
export function resolveDefaultProject(
	projects: ProjectSummary[],
	nodeID: string,
	directory: string,
): ProjectSummary | null {
	let best: ProjectSummary | null = null;
	for (const project of projectsOnNode(projects, nodeID)) {
		if (!isPathPrefix(project.canonical, directory)) continue;
		if (!best || project.canonical.length > best.canonical.length) best = project;
	}
	return best;
}

/**
 * projectNameError 校验新建项目的目录名。
 *
 * 只允许单段目录名：路径分隔符、相对路径与控制字符会让 agent 在
 * workspace root 之外落点，因此必须在输入阶段就拒绝；agent 侧仍会再校验一次。
 * 返回 null 表示合法，否则返回可直接展示给用户的中文原因。
 */
export function projectNameError(name: string): string | null {
	const trimmed = name.trim();
	if (trimmed === "") return "请输入项目名";
	if (Array.from(trimmed).length > 64) return "项目名最多 64 个字符";
	if (trimmed === "." || trimmed === "..") return "项目名不能是 . 或 ..";
	if (trimmed.startsWith(".")) return "项目名不能以 . 开头";
	if (trimmed.includes("/") || trimmed.includes("\\")) return "项目名不能包含路径分隔符";
	for (const char of trimmed) {
		const code = char.codePointAt(0) ?? 0;
		if (code < 0x20 || code === 0x7f) return "项目名不能包含控制字符";
	}
	return null;
}

/** sessionKey 用节点加会话 id 作为跨节点唯一键。 */
export function sessionKey(nodeID: string, sessionID: string): string {
	return `${nodeID}:${sessionID}`;
}
