import type { ControlEvent, OverviewNode, OverviewSession, SessionState } from "@lework/api";

// OverviewState 是客户端侧的“快照 + 增量”视图。
//
// seen 记录已经计过数的 permission ID：同一条 permission.asked 可能因重连
// 被重放，没有这层去重，审批数会凭空变大。它只影响展示，回复永远以
// permission ID 提交给服务端。
export interface OverviewState {
	nodes: OverviewNode[];
	seen: Record<string, true>;
}

const SEP = "\u0000";

// RESYNC_EVENT 由节点在重连后发出：它的事件流可能断档，派生状态必须丢弃重来。
export const RESYNC_EVENT = "agent.resync_required";

/** 判断事件是否要求丢弃某节点的派生状态并重新拉快照。 */
export function isResyncEvent(event: ControlEvent, nodeID?: string): boolean {
	return event.type === RESYNC_EVENT && (!nodeID || event.node_id === nodeID);
}

/**
 * isSessionListEvent 判断事件是否改变会话列表的成员或标题。
 *
 * 列表不参与 overview 增量：只有重拉快照才能看到新会话与改名。重连后的
 * resync 同理，断档期间可能刚好新建或删除过会话。
 */
export function isSessionListEvent(event: ControlEvent): boolean {
	if (event.type === RESYNC_EVENT) return true;
	return (
		event.type === "session.created" ||
		event.type === "session.updated" ||
		event.type === "session.deleted" ||
		event.type === "session.forked"
	);
}

function permissionKey(nodeID: string, sessionID: string, permissionID: string): string {
	return `${nodeID}${SEP}${sessionID}${SEP}${permissionID}`;
}

function cloneSession(session: OverviewSession): OverviewSession {
	return { ...session };
}

function cloneNode(node: OverviewNode): OverviewNode {
	return { ...node, sessions: node.sessions.map(cloneSession) };
}

function sortNodes(nodes: OverviewNode[]): OverviewNode[] {
	const cloned = nodes.map(cloneNode);
	for (const node of cloned) {
		node.sessions.sort((a, b) => b.last_activity.localeCompare(a.last_activity));
	}
	cloned.sort((a, b) => a.node_id.localeCompare(b.node_id));
	return cloned;
}

export function createOverviewState(nodes: OverviewNode[] = []): OverviewState {
	return {
		// 旧控制面不返回 pending_forms；先归一成 0，后续增量不必到处判空。
		nodes: sortNodes(
			nodes.map((node) => ({
				...node,
				pending_forms: node.pending_forms ?? 0,
				sessions: node.sessions.map((session) => ({
					...session,
					pending_forms: session.pending_forms ?? 0,
				})),
			})),
		),
		seen: {},
	};
}

function permissionIDOf(data: unknown): string | null {
	if (!data || typeof data !== "object") return null;
	const id = (data as { id?: unknown }).id;
	return typeof id === "string" && id !== "" ? id : null;
}

function titleOf(data: unknown): string | null {
	if (!data || typeof data !== "object") return null;
	const title = (data as { title?: unknown }).title;
	return typeof title === "string" && title !== "" ? title : null;
}

/** parentIDOf 解析子会话的父会话 ID；顶层会话返回 null。 */
function parentIDOf(data: unknown): string | null {
	if (!data || typeof data !== "object") return null;
	const parentID = (data as { parentID?: unknown }).parentID;
	return typeof parentID === "string" && parentID !== "" ? parentID : null;
}

/** formIDOf 解析表单 ID：created 在 data.form.id，其余事件在 data.id。 */
function formIDOf(event: ControlEvent): string | null {
	if (!event.data || typeof event.data !== "object") return null;
	const data = event.data as { id?: unknown; form?: unknown };
	if (event.type === "form.created") {
		if (!data.form || typeof data.form !== "object") return null;
		const id = (data.form as { id?: unknown }).id;
		return typeof id === "string" && id !== "" ? id : null;
	}
	return typeof data.id === "string" && data.id !== "" ? data.id : null;
}

function formKey(nodeID: string, sessionID: string, formID: string): string {
	return `${nodeID}${SEP}${sessionID}${SEP}form${SEP}${formID}`;
}

function dropSeen(seen: Record<string, true>, prefix: string): void {
	for (const key of Object.keys(seen)) {
		if (key.startsWith(prefix)) delete seen[key];
	}
}

// CHILD_STATE_WINDOW_MS 是子会话参与父会话状态聚合的新鲜度窗口，与后端
// overview 的 pruneAfter 一致：太久没动的孤儿子会话不能永久钉住父会话。
export const CHILD_STATE_WINDOW_MS = 30 * 60 * 1000;

/**
 * derivedState 把子会话的 running/waiting_permission 聚合回父会话。
 *
 * 后台 subagent 可能在父会话这一轮结束后继续跑，只看父会话会提前显示 idle。
 * 与后端一致：不聚合 error，陈旧子会话不参与。
 */
export function derivedState(
	node: OverviewNode | undefined,
	sessionID: string,
): SessionState | undefined {
	if (!node) return undefined;
	const session = node.sessions.find((candidate) => candidate.session_id === sessionID);
	if (!session) return undefined;

	const cutoff = Date.parse(session.last_activity) - CHILD_STATE_WINDOW_MS;
	let waiting = session.state === "waiting_permission";
	let running = session.state === "running";
	for (const child of node.sessions) {
		if (child.parent_id !== sessionID) continue;
		const at = Date.parse(child.last_activity);
		if (!Number.isNaN(cutoff) && !Number.isNaN(at) && at < cutoff) continue;
		if (child.state === "waiting_permission") waiting = true;
		if (child.state === "running") running = true;
	}

	if (waiting) return "waiting_permission";
	if (running) return "running";
	return session.state;
}

function applyState(session: OverviewSession, type: string): SessionState {
	switch (type) {
		case "session.execution.started":
			// 与后端 overview 投影保持一致：新一轮执行开始必须清掉上一轮的
			// idle/error，否则列表会一直停在旧状态直到下一次整页刷新。
			return "running";
		case "session.execution.failed":
			return "error";
		case "session.execution.succeeded":
		case "session.execution.interrupted":
			return "idle";
		case "permission.asked":
		case "permission.replied":
		case "permission.resolved":
			return "waiting_permission";
		default:
			return session.state || "running";
	}
}

/**
 * stateAfterPendingCleared 在最后一个待审批/表单处理后决定状态。
 *
 * 只有等待态可以回到 running：迟到的回复/取消不能把已经结束的 idle/error
 * 复活，否则列表会永久显示“运行中”。
 */
export function stateAfterPendingCleared(state: SessionState | null): SessionState {
	if (state === "idle" || state === "error" || state === "offline") return state;
	return "running";
}

// applyEvent 把一个事件并入快照。返回新的 state，不修改入参。
export function applyEvent(state: OverviewState, event: ControlEvent): OverviewState {
	if (event.type === RESYNC_EVENT) {
		const prefix = `${event.node_id}${SEP}`;
		const seen = { ...state.seen };
		dropSeen(seen, prefix);
		return {
			nodes: state.nodes.map((node) =>
				node.node_id === event.node_id ? { ...node, sessions: [], pending_forms: 0 } : node,
			),
			seen,
		};
	}

	// global 表单不属于任何会话，只能计在节点上；必须在 session_id 早退前处理。
	if (event.session_id === "global" && event.type.startsWith("form.")) {
		const seen = { ...state.seen };
		const nodes = state.nodes.map(cloneNode);
		let node = nodes.find((candidate) => candidate.node_id === event.node_id);
		if (!node) {
			node = {
				node_id: event.node_id,
				name: event.node_id,
				connected: false,
				pending_forms: 0,
				sessions: [],
			};
			nodes.push(node);
		}
		const formID = formIDOf(event);
		const key = formKey(event.node_id, "global", formID ?? "");
		if (event.type === "form.created") {
			if (formID && !seen[key]) {
				seen[key] = true;
				node.pending_forms = (node.pending_forms ?? 0) + 1;
			}
		} else {
			if (formID) delete seen[key];
			node.pending_forms = Math.max(0, (node.pending_forms ?? 0) - 1);
		}
		return { nodes: sortNodes(nodes), seen };
	}

	if (!event.session_id) return state;

	const at = event.time || new Date().toISOString();
	const seen = { ...state.seen };
	const nodes = state.nodes.map(cloneNode);

	let node = nodes.find((candidate) => candidate.node_id === event.node_id);
	if (!node) {
		node = {
			node_id: event.node_id,
			name: event.node_id,
			connected: false,
			pending_forms: 0,
			sessions: [],
		};
		nodes.push(node);
	}

	let session = node.sessions.find((candidate) => candidate.session_id === event.session_id);
	if (!session) {
		session = {
			session_id: event.session_id,
			state: "running",
			pending_permissions: 0,
			pending_forms: 0,
			last_activity: at,
		};
		node.sessions.push(session);
	}
	session.last_activity = at;

	const key = (permissionID: string) =>
		permissionKey(event.node_id, event.session_id as string, permissionID);

	switch (event.type) {
		case "permission.asked": {
			const permissionID = permissionIDOf(event.data);
			if (permissionID && !seen[key(permissionID)]) {
				seen[key(permissionID)] = true;
				session.pending_permissions += 1;
			}
			session.state = "waiting_permission";
			break;
		}

		case "permission.replied":
		case "permission.resolved": {
			const permissionID = permissionIDOf(event.data);
			if (permissionID) delete seen[key(permissionID)];
			// 没有 ID 的回复无法精确扣减，但也不能让计数卡住；
			// 下一次快照会给出权威值。
			session.pending_permissions = Math.max(0, session.pending_permissions - 1);
			session.state =
				session.pending_permissions + (session.pending_forms ?? 0) > 0
					? "waiting_permission"
					: stateAfterPendingCleared(session.state);
			break;
		}

		case "form.created": {
			const formID = formIDOf(event);
			if (formID && !seen[formKey(event.node_id, event.session_id, formID)]) {
				seen[formKey(event.node_id, event.session_id, formID)] = true;
				session.pending_forms = (session.pending_forms ?? 0) + 1;
			}
			session.state = "waiting_permission";
			break;
		}

		case "form.replied":
		case "form.cancelled": {
			const formID = formIDOf(event);
			if (formID) delete seen[formKey(event.node_id, event.session_id, formID)];
			session.pending_forms = Math.max(0, (session.pending_forms ?? 0) - 1);
			if (session.pending_permissions + session.pending_forms <= 0) {
				session.state = stateAfterPendingCleared(session.state);
			}
			break;
		}

		case "session.execution.failed":
		case "session.execution.succeeded":
		case "session.execution.interrupted":
			session.pending_permissions = 0;
			session.pending_forms = 0;
			dropSeen(seen, `${event.node_id}${SEP}${event.session_id}${SEP}`);
			session.state = applyState(session, event.type);
			break;

		case "session.created":
		case "session.updated": {
			const title = titleOf(event.data);
			if (title) session.title = title;
			const parentID = parentIDOf(event.data);
			if (parentID) session.parent_id = parentID;
			session.state = applyState(session, event.type);
			break;
		}

		default:
			session.state = applyState(session, event.type);
	}

	return { nodes: sortNodes(nodes), seen };
}
