import type { ProjectSummary, Session } from "@lework/api";

/** projectDisplayName 优先用用户别名，否则取 canonical 的最后一段。 */
export function projectDisplayName(project: { canonical: string; alias?: string }): string {
	const alias = project.alias?.trim();
	if (alias) return alias;
	const segments = project.canonical.replace(/\/+$/, "").split("/");
	return segments[segments.length - 1] || project.canonical;
}

/**
 * projectKeyOf 把 OpenCode 的 project id 转成聚合键。
 *
 * OpenCode 把所有无提交的 git 仓库都报成 "global"，只用 id 会让它们互相
 * 污染，因此这时拼上 canonical。与后端 projectKeyOf 必须保持一致。
 */
export function projectKeyOf(project: { id: string; canonical: string }): string {
	return project.id === "global" ? `${project.id}:${project.canonical}` : project.id;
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

/** isPathPrefix 判断 prefix 是否是 path 的目录前缀，按 / 分段避免 /w/rep 匹配 /w/repo。 */
export function isPathPrefix(prefix: string, path: string): boolean {
	const clean = (value: string) => value.replace(/\/+$/, "") || "/";
	const parent = clean(prefix);
	const target = clean(path);
	if (parent === "/") return target.startsWith("/");
	return target === parent || target.startsWith(`${parent}/`);
}

/**
 * orderProjects 把「我的」置顶，其余按最后活动时间倒序。
 *
 * inboxKey 为空时退化为纯时间排序；相同时间用 key 稳定排序，避免列表
 * 在两次刷新之间跳动。
 */
export function orderProjects(
	projects: ProjectSummary[],
	inboxKey?: string | null,
): ProjectSummary[] {
	return [...projects].sort((left, right) => {
		if (inboxKey) {
			const leftInbox = left.key === inboxKey;
			const rightInbox = right.key === inboxKey;
			if (leftInbox !== rightInbox) return leftInbox ? -1 : 1;
		}
		const leftTime = Date.parse(left.last_seen ?? "");
		const rightTime = Date.parse(right.last_seen ?? "");
		if (!Number.isNaN(leftTime) && !Number.isNaN(rightTime) && leftTime !== rightTime) {
			return rightTime - leftTime;
		}
		return left.key.localeCompare(right.key);
	});
}

/**
 * projectDirectoryOnNode 返回项目在指定节点上的检出路径。
 *
 * 同一 git 项目 id 相同，但两台机器上的 checkout 路径可能不同，顶层
 * canonical 只是聚合展示值。节点没上报路径时退回顶层值，兼容老控制面。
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
export function nodeCanCreateSession(node: {
	connected: boolean;
	capabilities?: string[];
}): boolean {
	if (!node.connected) return false;
	if (!node.capabilities || node.capabilities.length === 0) return true;
	return node.capabilities.includes("session.create");
}

/**
 * nodeCanCreateProject 判断节点能否接收「新建项目」。
 *
 * 与新建会话同一条兼容策略：能力列表为空表示旧 agent 没上报，先展示入口，
 * 调用失败再提示升级；显式缺 project.create 则直接隐藏。
 */
export function nodeCanCreateProject(node: {
	connected: boolean;
	capabilities?: string[];
}): boolean {
	if (!node.connected) return false;
	if (!node.capabilities || node.capabilities.length === 0) return true;
	return node.capabilities.includes("project.create");
}

/**
 * nodeCanFork 判断节点能否从历史消息分叉会话。
 *
 * 与新建会话同一条兼容策略：能力列表为空表示旧 agent 没上报，先展示入口，
 * 调用失败再提示升级；显式缺 session.fork 则隐藏。
 */
export function nodeCanFork(node: { connected: boolean; capabilities?: string[] }): boolean {
	if (!node.connected) return false;
	if (!node.capabilities || node.capabilities.length === 0) return true;
	return node.capabilities.includes("session.fork");
}

export interface InboxResolution {
	project: ProjectSummary | null;
	nodeID: string | null;
	unresolved: boolean;
}

/**
 * resolveInbox 在聚合项目里解析「我的」实际指向哪个项目。
 *
 * 「我的」不是 OpenCode 的特殊项目，而是一条偏好：某个节点上的目录。
 * 目录可能位于某个仓库内部，此时「我的」就是那个仓库——因此取 canonical
 * 是目录前缀且最深的项目，而不是要求路径完全相等。
 *
 * onlineNodeIDs 缺省时从项目节点信息里推断，便于纯逻辑测试与调用方简化。
 */
export function resolveInbox(
	projects: ProjectSummary[],
	dirByNode: Record<string, string>,
	onlineNodeIDs?: string[],
): InboxResolution {
	const entries = Object.entries(dirByNode).filter(([, dir]) => dir.trim() !== "");
	if (entries.length === 0) return { project: null, nodeID: null, unresolved: true };

	const online = new Set(
		onlineNodeIDs ??
			projects.flatMap((project) =>
				project.nodes.filter((node) => node.online).map((node) => node.node_id),
			),
	);

	const preferred = entries.find(([nodeID]) => online.has(nodeID)) ?? entries[0];
	if (!preferred) return { project: null, nodeID: null, unresolved: true };

	const [nodeID, dir] = preferred;
	let best: ProjectSummary | null = null;
	for (const project of projects) {
		const onNode = project.nodes.some((node) => node.node_id === nodeID);
		if (!onNode || !isPathPrefix(project.canonical, dir)) continue;
		if (!best || project.canonical.length > best.canonical.length) best = project;
	}

	return { project: best, nodeID, unresolved: best === null };
}

export interface TargetResolution {
	nodeID: string | null;
	reason: "ok" | "no-node";
}

/**
 * resolveTarget 决定在哪个节点上新建会话。
 *
 * 优先用户指定的主节点；主节点离线时退回该项目最近出现过的在线节点；
 * 全离线时返回 no-node，让界面禁用发送而不是静默失败。
 */
export function resolveTarget(project: ProjectSummary, onlineNodeIDs: string[]): TargetResolution {
	const online = new Set(onlineNodeIDs);
	if (project.primary_node_id && online.has(project.primary_node_id)) {
		return { nodeID: project.primary_node_id, reason: "ok" };
	}

	let best: { nodeID: string; at: number } | null = null;
	for (const node of project.nodes) {
		if (!online.has(node.node_id)) continue;
		const at = Date.parse(node.last_seen ?? "");
		const stamp = Number.isNaN(at) ? 0 : at;
		if (!best || stamp > best.at) best = { nodeID: node.node_id, at: stamp };
	}
	if (!best) return { nodeID: null, reason: "no-node" };
	return { nodeID: best.nodeID, reason: "ok" };
}

export type TaskTargetReason = "ok" | "no-node" | "no-dir";

/** TaskTarget 是首页「直接发任务」实际落到哪个节点、哪个目录。 */
export interface TaskTarget {
	nodeID: string | null;
	directory: string;
	/** 草稿 scope 与项目身份用的键；项目已存在时就是聚合键。 */
	scopeKey: string;
	/** 目标项目聚合键；null 表示落到节点的「我的目录」。 */
	projectKey: string | null;
	/** 刚创建、OpenCode 还没登记的项目名；有值时用来展示 chip。 */
	pendingName?: string;
	reason: TaskTargetReason;
}

/**
 * resolveTaskTarget 决定首页输入的任务发往哪里。
 *
 * 首页只回答「现在要做什么」，不该让用户先选机器：项目已经存在时只看项目
 * 本身（主节点 → 最近在线节点），偏好目录所在节点离线也不影响发送。目录
 * 用被选中节点自己的 canonical——同一项目在不同机器上的检出路径可能不同。
 * 项目还没创建时才退回偏好目录，用第一条消息把它创建出来。
 */
export function resolveTaskTarget(
	inbox: InboxResolution,
	dirByNode: Record<string, string>,
	onlineNodeIDs: string[],
): TaskTarget {
	if (inbox.project) {
		const target = resolveTarget(inbox.project, onlineNodeIDs);
		return {
			nodeID: target.nodeID,
			directory:
				target.nodeID === null
					? inbox.project.canonical
					: projectDirectoryOnNode(inbox.project, target.nodeID),
			scopeKey: inbox.project.key,
			projectKey: inbox.project.key,
			reason: target.reason,
		};
	}

	const dir = inbox.nodeID ? (dirByNode[inbox.nodeID] ?? "") : "";
	if (!inbox.nodeID || dir === "") {
		return { nodeID: null, directory: "", scopeKey: "", projectKey: null, reason: "no-dir" };
	}

	const online = onlineNodeIDs.includes(inbox.nodeID);
	return {
		nodeID: online ? inbox.nodeID : null,
		directory: dir,
		scopeKey: `inbox:${inbox.nodeID}:${dir}`,
		projectKey: null,
		reason: online ? "ok" : "no-node",
	};
}

/**
 * shouldRouteTask 判断发送前是否值得让节点自动归类。
 *
 * 只在「用户没显式选项目、目标就是节点默认目录」时询问；任何显式选择
 * （项目、待建项目、其他引擎、斜杠命令）都表示用户已经决定了去向。
 */
export function shouldRouteTask(input: {
	selection: TaskSelection | null;
	target: TaskTarget;
	dirByNode: Record<string, string>;
	engine: string;
	hasCommand: boolean;
	text: string;
}): boolean {
	if (input.text.trim() === "") return false;
	if (input.hasCommand) return false;
	if (input.engine !== "opencode") return false;
	if (input.selection?.projectKey || input.selection?.pendingProject) return false;
	if (input.target.pendingName || input.target.reason !== "ok" || !input.target.nodeID)
		return false;

	const inbox = input.dirByNode[input.target.nodeID]?.trim();
	if (!inbox) return false;
	const clean = (value: string) => value.replace(/\/+$/, "") || "/";
	return clean(input.target.directory) === clean(inbox);
}

/** 刚创建的空项目；OpenCode 要到第一条会话才登记它。 */ export interface PendingProject {
	name: string;
	directory: string;
}

/** TaskSelection 是用户在新任务页的显式选择；只在本次停留有效。 */
export interface TaskSelection {
	nodeID: string | null;
	/** null 表示「我的目录」，不是某个具体项目。 */
	projectKey: string | null;
	/** 新建项目成功后、发出第一条任务前的临时目标。 */
	pendingProject?: PendingProject | null;
}

/**
 * resolveSelectionTarget 把显式选择落到具体节点与目录。
 *
 * 选择必须能随时失效：节点离线、项目从该节点消失时回退到「我的」默认
 * 目标，避免把任务发往已经不可用的机器。切节点后原项目不在新节点上时，
 * 也回落到该节点自己的「我的目录」。
 */
export function resolveSelectionTarget(
	selection: TaskSelection | null,
	projects: ProjectSummary[],
	dirByNode: Record<string, string>,
	onlineNodeIDs: string[],
	inbox: InboxResolution,
): TaskTarget {
	const fallback = resolveTaskTarget(inbox, dirByNode, onlineNodeIDs);
	const nodeID = selection?.nodeID ?? null;
	if (!nodeID || !onlineNodeIDs.includes(nodeID)) return fallback;

	const pending = selection?.pendingProject;
	if (pending && pending.directory.trim() !== "") {
		return {
			nodeID,
			directory: pending.directory,
			scopeKey: `pending:${nodeID}:${pending.directory}`,
			projectKey: null,
			pendingName: pending.name,
			reason: "ok",
		};
	}

	const projectKey = selection?.projectKey ?? null;
	const project = projectKey
		? (projectsOnNode(projects, nodeID).find((item) => item.key === projectKey) ?? null)
		: null;
	if (!project) {
		const directory = dirByNode[nodeID] ?? "";
		if (directory === "") {
			return { nodeID, directory: "", scopeKey: "", projectKey: null, reason: "no-dir" };
		}
		return {
			nodeID,
			directory,
			scopeKey: `inbox:${nodeID}:${directory}`,
			projectKey: null,
			reason: "ok",
		};
	}

	return {
		nodeID,
		directory: projectDirectoryOnNode(project, nodeID),
		scopeKey: project.key,
		projectKey: project.key,
		reason: "ok",
	};
}

/**
 * resolveDefaultProjectSelection 把账号偏好里的默认项目落到一个显式选择。
 *
 * 默认项目不存在或所有节点离线时返回 null，让首页继续使用「我的目录」，
 * 而不是把一个不可用的目标塞进选择状态。
 */
export function resolveDefaultProjectSelection(
	projects: ProjectSummary[],
	defaultProjectKey: string,
	onlineNodeIDs: string[],
): TaskSelection | null {
	if (!defaultProjectKey) return null;
	const project = projects.find((item) => item.key === defaultProjectKey);
	if (!project) return null;
	const target = resolveTarget(project, onlineNodeIDs);
	if (!target.nodeID) return null;
	return { nodeID: target.nodeID, projectKey: project.key };
}

/**
 * findProjectForSession 反查会话属于哪个聚合项目。
 *
 * 会话只带 OpenCode 的 projectID，而「global」被多个无提交仓库共享，
 * 因此 global 还要用目录前缀挑出最深的那一个。传入 nodeID 时只看该节点
 * 上的项目。同一目录可能残留多个 project id，项目列表按 canonical 去重后
 * 只留一个；projectID 没命中时按目录兜底，否则会话会从分组里消失。
 * 返回 null 表示项目尚未聚合出来（例如刚创建完会话、控制面还没来得及刷新）。
 */
export function findProjectForSession(
	session: Session,
	projects: ProjectSummary[],
	nodeID?: string,
): ProjectSummary | null {
	const directory = session.directory ?? "";
	const candidates = nodeID ? projectsOnNode(projects, nodeID) : projects;
	if (session.project_key) {
		// 服务端已解析归属：命中现有卡就用它，对不上再退回旧的 projectID/目录逻辑。
		const exact = candidates.find((project) => project.key === session.project_key);
		if (exact) return exact;
	}
	let best: ProjectSummary | null = null;

	for (const project of candidates) {
		const sameProject = session.projectID
			? session.projectID === "global"
				? project.id === "global" && isPathPrefix(project.canonical, directory)
				: project.key === session.projectID
			: isPathPrefix(project.canonical, directory);
		if (!sameProject) continue;
		if (!best || project.canonical.length > best.canonical.length) best = project;
	}
	if (best) return best;

	if (!directory) return null;
	for (const project of candidates) {
		if (!isPathPrefix(project.canonical, directory)) continue;
		if (!best || project.canonical.length > best.canonical.length) best = project;
	}
	return best;
}

export interface SessionRef {
	nodeID: string;
	session: Session;
}

/**
 * groupSessionsByProject 按项目聚合键给会话分组。
 *
 * 用 projectID 而不是目录前缀：会话可以在项目子目录里创建，前缀过滤会漏。
 */
export function groupSessionsByProject(
	sessions: SessionRef[],
	keyOf: (session: Session) => string,
): Record<string, SessionRef[]> {
	const out: Record<string, SessionRef[]> = {};
	for (const ref of sessions) {
		const key = keyOf(ref.session);
		const bucket = out[key];
		if (bucket) {
			bucket.push(ref);
		} else {
			out[key] = [ref];
		}
	}
	return out;
}
