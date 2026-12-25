import type { ProjectSummary, SessionState } from "@lework/api";

import { findProjectForSession, orderProjects } from "../projects/model";
import { type ProjectSessionRef, sortSessionsByActivity } from "../sessions/select";

/** RECENT_SESSION_LIMIT 是侧边栏每个项目至少露出的会话数；运行中/待审批的会话另算。 */
export const RECENT_SESSION_LIMIT = 3;

/** SidebarGroup 是侧边栏里的一个项目分组。 */
export interface SidebarGroup {
	project: ProjectSummary;
	/** 该项目最近活动的会话，至少 RECENT_SESSION_LIMIT 条，且包含全部在途会话。 */
	recent: ProjectSessionRef[];
	/** 该项目在当前在线节点上的会话总数，决定是否显示「全部会话」。 */
	total: number;
	/**
	 * lastActivityAt 是该组在线会话里最新的 updatedAt（毫秒），没有会话时为 0。
	 *
	 * 项目排序必须用它，不能用 project.last_seen：后者由控制面按「节点心跳 +
	 * 索引写入时间」盖章，同一节点上所有项目几乎同时刷新，排序会永远停在
	 * 同一个名字序，看起来像「长期不变」。
	 */
	lastActivityAt: number;
}

/**
 * buildSidebarGroups 把跨节点会话按项目分组，供侧边栏渲染。
 *
 * 侧边栏只回答「最近在哪个项目做了什么」：项目按组内最新会话时间倒序，
 * 每个项目只留最近几条会话；完整列表在项目页。离线节点的会话不出现，
 * 因为控制面没有缓存会话快照，点进去也只会失败。
 *
 * 名额是 RECENT_SESSION_LIMIT 与在途会话数（运行中 / 等待审批）的较大者：
 * 固定 3 条会把第 4 个正在执行的会话藏起来，用户会以为它没在跑。等待审批
 * 仍排在运行中之前，归档会话不参与插队，只用剩余名额。
 */
export function buildSidebarGroups(
	projects: ProjectSummary[],
	sessions: ProjectSessionRef[],
	onlineNodeIDs: string[],
	inboxKey?: string | null,
	stateOf?: (nodeID: string, sessionID: string) => SessionState | undefined,
	isArchived?: (nodeID: string, sessionID: string) => boolean,
): SidebarGroup[] {
	const online = new Set(onlineNodeIDs);
	const archivedOf = (ref: ProjectSessionRef) => isArchived?.(ref.nodeID, ref.session.id) ?? false;

	// 先给每条会话定一个归属：目录兜底可能命中多层项目，按最深的那条算，
	// 避免同一会话同时出现在父项目和子项目里。
	const assigned = new Map<string, ProjectSessionRef[]>();
	for (const ref of sessions) {
		if (!online.has(ref.nodeID)) continue;
		const project = findProjectForSession(ref.session, projects, ref.nodeID);
		if (!project) continue;
		const list = assigned.get(project.key);
		if (list) list.push(ref);
		else assigned.set(project.key, [ref]);
	}

	const groups = orderProjects(projects, inboxKey).map((project) => {
		const sorted = sortSessionsByActivity(assigned.get(project.key) ?? [], archivedOf);

		return {
			project,
			recent: selectRecent(sorted, stateOf, isArchived),
			total: sorted.length,
			lastActivityAt: latestActivity(sorted, isArchived),
		};
	});

	return sortGroupsByActivity(groups, inboxKey);
}

// latestActivity 取一组会话里最新的 updatedAt。
//
// 用全组而不是 recent[0]：recent 会被「等待审批优先」重排，头部未必是最新的。
// 优先取最新的未归档活动；只有全组都已归档时才退回归档活动，让该组仍有一个
// 可用的排序键。
function latestActivity(
	sorted: ProjectSessionRef[],
	isArchived?: (nodeID: string, sessionID: string) => boolean,
): number {
	const active = sorted.filter((ref) => !isArchived?.(ref.nodeID, ref.session.id));
	const candidates = active.length > 0 ? active : sorted;
	let latest = 0;
	for (const ref of candidates) {
		const at = Date.parse(ref.session.updatedAt ?? "");
		if (!Number.isNaN(at) && at > latest) latest = at;
	}
	return latest;
}

// sortGroupsByActivity 把「我的」置顶，其余按组内最新会话时间倒序。
//
// 依赖 Array.prototype.sort 的稳定性：lastActivityAt 相同的两组保留
// orderProjects 给出的顺序（last_seen 倒序、再按 key），跨刷新不会跳。
function sortGroupsByActivity(groups: SidebarGroup[], inboxKey?: string | null): SidebarGroup[] {
	return [...groups].sort((left, right) => {
		const leftArchived = Boolean(left.project.archived);
		const rightArchived = Boolean(right.project.archived);
		if (leftArchived !== rightArchived) return leftArchived ? 1 : -1;
		if (inboxKey) {
			const leftInbox = left.project.key === inboxKey;
			const rightInbox = right.project.key === inboxKey;
			if (leftInbox !== rightInbox) return leftInbox ? -1 : 1;
		}
		return right.lastActivityAt - left.lastActivityAt;
	});
}

// selectRecent 在活动序基础上把在途会话（等待审批、运行中）提前并全部保留；
// 名额取 RECENT_SESSION_LIMIT 与在途会话数的较大者，其余按活动时间补足。
// 归档会话只用剩余名额，即使正在等待审批也不插队。
function selectRecent(
	sorted: ProjectSessionRef[],
	stateOf?: (nodeID: string, sessionID: string) => SessionState | undefined,
	isArchived?: (nodeID: string, sessionID: string) => boolean,
): ProjectSessionRef[] {
	const archived = (ref: ProjectSessionRef) => isArchived?.(ref.nodeID, ref.session.id) ?? false;
	const active = sorted.filter((ref) => !archived(ref));
	const archivedRefs = sorted.filter(archived);
	const stateOfRef = (ref: ProjectSessionRef) => stateOf?.(ref.nodeID, ref.session.id);

	// 等待审批最急，排在运行中之前；两者都不受固定条数截断。
	const pinned = [
		...active.filter((ref) => stateOfRef(ref) === "waiting_permission"),
		...active.filter((ref) => stateOfRef(ref) === "running"),
	];
	const pinnedSet = new Set(pinned);
	const rest = active.filter((ref) => !pinnedSet.has(ref));

	const limit = Math.max(RECENT_SESSION_LIMIT, pinned.length);
	const picked = [...pinned, ...rest].slice(0, limit);
	return [...picked, ...archivedRefs.slice(0, limit - picked.length)];
}

/**
 * formatRelativeTime 把时间戳压缩成侧边栏宽度内能读的一小段。
 *
 * 既接受 ISO 字符串（服务端字段）也接受毫秒数（本地聚合出的 lastActivityAt）。
 * 刚刚 / 分钟 / 小时 / 昨天 / 天，超过一周退回月日；空值与非法值返回空串，
 * 让调用方直接省略，而不是显示 Invalid Date。
 */
export function formatRelativeTime(value: string | number | undefined, now = Date.now()): string {
	if (!value) return "";
	const at = typeof value === "number" ? value : Date.parse(value);
	if (Number.isNaN(at)) return "";

	const diff = now - at;
	if (diff < 60_000) return "刚刚";

	const minutes = Math.floor(diff / 60_000);
	if (minutes < 60) return `${minutes} 分钟前`;

	const hours = Math.floor(minutes / 60);
	if (hours < 24) return `${hours} 小时前`;

	const days = Math.floor(hours / 24);
	if (days === 1) return "昨天";
	if (days < 7) return `${days} 天前`;

	const date = new Date(at);
	return `${date.getMonth() + 1} 月 ${date.getDate()} 日`;
}
