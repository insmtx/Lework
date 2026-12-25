import {
	archivedSessionKeys,
	DEFAULT_PROJECT_PREFERENCE,
	isSessionArchived,
	type NodeView,
	type ProjectCreateResult,
	type ProjectSummary,
	sessionArchiveKey,
	sessionArchiveValue,
	withSessionArchived,
} from "@lework/api";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { createClient } from "../api/client";
import { useControlEvents } from "../events/use-control-events";
import type { Settings } from "../settings/settings";
import { type InboxResolution, resolveInbox } from "./model";

/** INBOX_DIR_PREFIX 是「我的目录」偏好的键前缀，后缀是节点 ID。 */
export const INBOX_DIR_PREFIX = "inbox.dir.";

export interface ProjectsState {
	projects: ProjectSummary[];
	nodes: NodeView[];
	/** 每个节点的「我的目录」：用户偏好优先，缺省取 workspace root。 */
	dirByNode: Record<string, string>;
	inbox: InboxResolution;
	/** 已归档会话的完整键，只在偏好重新加载后更新，供排序/筛选。 */
	archived: ReadonlySet<string>;
	isArchived: (nodeID: string, sessionID: string) => boolean;
	/** 点击后的乐观归档标记，供行样式/图标。 */
	isMarkedArchived: (nodeID: string, sessionID: string) => boolean;
	/** setArchived 乐观写偏好；失败按原值回滚，不向页面抛错。 */
	setArchived: (nodeID: string, sessionID: string, archived: boolean) => Promise<void>;
	loading: boolean;
	error: string | null;
	refresh: () => void;
	connected: boolean;
	createProject: (nodeID: string, name: string) => Promise<ProjectCreateResult>;
	setPrimaryNode: (projectKey: string, nodeID: string) => Promise<void>;
	setProjectArchived: (projectKey: string, archived: boolean) => Promise<void>;
	setInboxDir: (nodeID: string, dir: string) => Promise<void>;
	/** 进入新任务页时默认定位的项目；空串表示跟随「我的目录」。 */
	defaultProjectKey: string;
	setDefaultProject: (projectKey: string) => Promise<void>;
}

/**
 * useProjects 维护项目聚合快照（项目 + 节点 + 偏好）。
 *
 * 事件只触发重新拉取，不在客户端重放项目变更：控制面是唯一聚合者，
 * 客户端拿到的永远是完整视图。刷新做了 300ms 防抖，避免一批事件打出
 * 十几次请求。
 */
export function useProjects(settings: Settings | null): ProjectsState {
	const [projects, setProjects] = useState<ProjectSummary[]>([]);
	const [nodes, setNodes] = useState<NodeView[]>([]);
	const [preferences, setPreferences] = useState<Record<string, string>>({});
	const [settled, setSettled] = useState<Record<string, string>>({});
	const [loading, setLoading] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

	// settle 为 false 时只更新偏好快照（行标记），不改排序用的 settled：
	// 控制面事件每 300ms 就会触发一次刷新，若在这里 settle，归档行会被立刻挤走。
	const load = useCallback(
		(settle: boolean) => {
			if (!settings) return;
			setLoading(true);
			setError(null);
			const client = createClient(settings);
			void Promise.all([client.listProjects(), client.listNodes(), client.getPreferences()])
				.then(([nextProjects, nextNodes, nextPreferences]) => {
					setProjects(nextProjects);
					setNodes(nextNodes);
					setPreferences(nextPreferences);
					if (settle) setSettled(nextPreferences);
				})
				.catch((caught: unknown) => {
					setError(caught instanceof Error ? caught.message : "failed to load projects");
				})
				.finally(() => setLoading(false));
		},
		[settings],
	);

	const refresh = useCallback(() => load(true), [load]);

	const scheduleRefresh = useCallback(() => {
		if (timerRef.current) clearTimeout(timerRef.current);
		timerRef.current = setTimeout(() => {
			timerRef.current = null;
			load(false);
		}, 300);
	}, [load]);

	useEffect(() => {
		if (settings) refresh();
	}, [settings, refresh]);

	useEffect(
		() => () => {
			if (timerRef.current) clearTimeout(timerRef.current);
		},
		[],
	);

	const { connected } = useControlEvents(settings, scheduleRefresh, refresh);

	const dirByNode = useMemo(() => {
		const out: Record<string, string> = {};
		for (const node of nodes) {
			const preferred = preferences[`${INBOX_DIR_PREFIX}${node.id}`];
			const dir = preferred || node.workspace_roots?.[0] || "";
			if (dir) out[node.id] = dir;
		}
		return out;
	}, [nodes, preferences]);

	const onlineNodeIDs = useMemo(
		() => nodes.filter((node) => node.connected).map((node) => node.id),
		[nodes],
	);

	const inbox = useMemo(
		() => resolveInbox(projects, dirByNode, onlineNodeIDs),
		[projects, dirByNode, onlineNodeIDs],
	);

	// 偏好对象每次控制面事件刷新都会换引用；按内容签名重建 Set，内容不变时复用
	// 同一引用，否则下游依赖 isArchived 的 effect 会跟着每次刷新重跑。
	const settledSignature = useMemo(
		() => [...archivedSessionKeys(settled)].sort().join("\n"),
		[settled],
	);
	const markedSignature = useMemo(
		() => [...archivedSessionKeys(preferences)].sort().join("\n"),
		[preferences],
	);

	const archived = useMemo(
		() => new Set(settledSignature ? settledSignature.split("\n") : []),
		[settledSignature],
	);
	const marked = useMemo(
		() => new Set(markedSignature ? markedSignature.split("\n") : []),
		[markedSignature],
	);

	const isArchived = useCallback(
		(nodeID: string, sessionID: string) => isSessionArchived(archived, nodeID, sessionID),
		[archived],
	);

	const isMarkedArchived = useCallback(
		(nodeID: string, sessionID: string) => isSessionArchived(marked, nodeID, sessionID),
		[marked],
	);

	const setArchived = useCallback(
		async (nodeID: string, sessionID: string, next: boolean) => {
			if (!settings) return;
			const key = sessionArchiveKey(nodeID, sessionID);
			const previous = preferences[key];
			// 先本地生效；失败按旧值回滚，不能取反：从未归档过的会话会被误标为已归档。
			setPreferences((current) => withSessionArchived(current, nodeID, sessionID, next));
			try {
				await createClient(settings).setPreference(key, sessionArchiveValue(next));
			} catch {
				setPreferences((current) => {
					const restored = { ...current };
					if (previous === undefined) delete restored[key];
					else restored[key] = previous;
					return restored;
				});
			}
		},
		[settings, preferences],
	);

	const createProject = useCallback(
		async (nodeID: string, name: string): Promise<ProjectCreateResult> => {
			if (!settings) throw new Error("尚未连接控制面");
			// 目录创建成功后 OpenCode 还没有登记这个项目，列表刷新可能暂时看不到；
			// 调用方用返回的 canonical 维护待建选择。
			const created = await createClient(settings).createProject(nodeID, name);
			refresh();
			return created;
		},
		[settings, refresh],
	);

	const setPrimaryNode = useCallback(
		async (projectKey: string, nodeID: string) => {
			if (!settings) return;
			await createClient(settings).setProjectPrimaryNode(projectKey, nodeID);
			refresh();
		},
		[settings, refresh],
	);

	const setProjectArchived = useCallback(
		async (projectKey: string, archived: boolean) => {
			if (!settings) return;
			const previous = projects.find((item) => item.key === projectKey)?.archived;
			setProjects((current) =>
				current.map((item) => (item.key === projectKey ? { ...item, archived } : item)),
			);
			try {
				await createClient(settings).setProjectArchived(projectKey, archived);
				refresh();
			} catch (caught) {
				setProjects((current) =>
					current.map((item) => (item.key === projectKey ? { ...item, archived: previous } : item)),
				);
				throw caught;
			}
		},
		[settings, projects, refresh],
	);

	const setInboxDir = useCallback(
		async (nodeID: string, dir: string) => {
			if (!settings) return;
			await createClient(settings).setPreference(`${INBOX_DIR_PREFIX}${nodeID}`, dir);
			refresh();
		},
		[settings, refresh],
	);

	const defaultProjectKey = preferences[DEFAULT_PROJECT_PREFERENCE] ?? "";
	const setDefaultProject = useCallback(
		async (projectKey: string) => {
			if (!settings) return;
			await createClient(settings).setPreference(DEFAULT_PROJECT_PREFERENCE, projectKey);
			setPreferences((current) => ({ ...current, [DEFAULT_PROJECT_PREFERENCE]: projectKey }));
		},
		[settings],
	);

	return {
		projects,
		nodes,
		dirByNode,
		inbox,
		archived,
		isArchived,
		isMarkedArchived,
		setArchived,
		loading,
		error,
		refresh,
		connected,
		createProject,
		setPrimaryNode,
		setProjectArchived,
		setInboxDir,
		defaultProjectKey,
		setDefaultProject,
	};
}
