import type { ProjectSummary, Session } from "@lework/api";

import { findProjectForSession, isPathPrefix } from "../projects/model";

/** SessionRef 把一个会话与其所在节点绑定，避免跨节点 id 冲突。 */
export interface ProjectSessionRef {
	nodeID: string;
	session: Session;
}

/**
 * sessionMatchesProject 判断会话是否属于给定项目。
 *
 * 优先用 OpenCode 的 projectID：会话可以在项目子目录里创建，按目录前缀
 * 过滤会漏。老控制面不返回 projectID 时才退回 canonical 前缀匹配。
 * 「global」聚合键额外要求目录落在该项目 canonical 之下，因为多个无提交
 * 仓库共享同一个 projectID。
 */
export function sessionMatchesProject(
	session: Session,
	projectKey: string,
	canonical: string,
): boolean {
	if (session.project_key && session.project_key === projectKey) return true;
	if (session.projectID) {
		if (projectKey.startsWith("global:")) {
			return session.projectID === "global" && isPathPrefix(canonical, session.directory ?? "");
		}
		return session.projectID === projectKey;
	}
	return isPathPrefix(canonical, session.directory ?? "");
}

/**
 * selectNodeSessions 取出某节点上的会话。
 *
 * 会话页不再自己拉列表：根布局持有的会话列表已经由事件驱动刷新，页面只
 * 按节点过滤。这样标题、兄弟会话与侧栏永远来自同一份快照。
 */
export function selectNodeSessions(refs: ProjectSessionRef[], nodeID: string): Session[] {
	return refs.filter((ref) => ref.nodeID === nodeID).map((ref) => ref.session);
}

/**
 * selectProjectSessionRefs 从跨节点会话列表里挑出属于该项目的行。
 *
 * 必须传全部项目，让目录兜底走最长前缀：只拿当前项目比对会把嵌套子项目的
 * 会话也算进来。项目页与会话页共用根布局的同一份会话快照，避免各自拉取后
 * 在页面上不同步。
 */
export function selectProjectSessionRefs(
	refs: ProjectSessionRef[],
	project: ProjectSummary,
	projects: ProjectSummary[],
	isArchived?: (ref: ProjectSessionRef) => boolean,
): ProjectSessionRef[] {
	return sortSessionsByActivity(
		refs.filter(
			(ref) => findProjectForSession(ref.session, projects, ref.nodeID)?.key === project.key,
		),
		isArchived,
	);
}

/** selectProjectSessions 过滤出属于该项目的会话，保持服务端顺序。 */
export function selectProjectSessions(
	refs: ProjectSessionRef[],
	projectKey: string,
	canonical: string,
): ProjectSessionRef[] {
	return refs.filter((ref) => sessionMatchesProject(ref.session, projectKey, canonical));
}

/**
 * selectSiblingSessions 选出与当前会话同项目（同节点）的会话。
 *
 * 会话页只知道节点和会话 id，没有项目上下文；用 projectID 或目录反查
 * 出项目后复用同一套匹配规则，避免按字符串前缀把兄弟仓库的会话混进来。
 */
export function selectSiblingSessions(
	sessions: Session[],
	projectKey: string,
	canonical: string,
	isArchived?: (session: Session) => boolean,
): Session[] {
	const refs = sessions.map((session) => ({ nodeID: "", session }));
	return sortSessionsByActivity(
		selectProjectSessions(refs, projectKey, canonical),
		isArchived ? (ref) => isArchived(ref.session) : undefined,
	).map((ref) => ref.session);
}

/**
 * sortSessionsByActivity 按最近更新时间倒序；缺失时间的会话保持在末尾，
 * 不参与比较，避免把服务端顺序打乱。归档会话整体排到未归档之后：sort 稳定，
 * 两个分区内部仍按活动时间排，归档项不会因为时间新而插队。
 */
export function sortSessionsByActivity(
	refs: ProjectSessionRef[],
	isArchived?: (ref: ProjectSessionRef) => boolean,
): ProjectSessionRef[] {
	const stamp = (ref: ProjectSessionRef) => Date.parse(ref.session.updatedAt ?? "");
	return [...refs].sort((left, right) => {
		const leftArchived = isArchived?.(left) ?? false;
		const rightArchived = isArchived?.(right) ?? false;
		if (leftArchived !== rightArchived) return leftArchived ? 1 : -1;
		const leftAt = stamp(left);
		const rightAt = stamp(right);
		const leftValid = !Number.isNaN(leftAt);
		const rightValid = !Number.isNaN(rightAt);
		if (leftValid && rightValid && leftAt !== rightAt) return rightAt - leftAt;
		if (leftValid !== rightValid) return leftValid ? -1 : 1;
		return 0;
	});
}

/** RecentProjectOption 是最近会话筛选弹层里的一项。 */
export interface RecentProjectOption {
	key: string;
	label: string;
}

/**
 * recentProjectOptions 从最近会话行里提取可筛选的项目。
 *
 * 只列出现过的项目并按出现顺序去重：筛选一个没有最近会话的项目只会得到
 * 空列表；没有归属项目的行（key 为 null）只在「全部」下出现。
 */
export function recentProjectOptions(
	rows: { projectKey: string | null; projectName: string }[],
): RecentProjectOption[] {
	const seen = new Set<string>();
	const out: RecentProjectOption[] = [];
	for (const row of rows) {
		if (!row.projectKey || seen.has(row.projectKey)) continue;
		seen.add(row.projectKey);
		out.push({ key: row.projectKey, label: row.projectName || row.projectKey });
	}
	return out;
}

/**
 * nextRecentLimit 推进首页最近会话的一页露出条数。
 *
 * 下限固定为一页：空列表时若算出 0，之后会话刷新出来也会一直显示空列表，
 * 而首页的「该项目暂无最近会话」就成了假话。
 */
export function nextRecentLimit(current: number, total: number, page: number): number {
	return Math.max(page, Math.min(current + page, total));
}
