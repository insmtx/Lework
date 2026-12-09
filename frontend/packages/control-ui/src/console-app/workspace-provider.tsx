"use client";

import { isUnread, type Watermarks, watermarkKey } from "@lework/api";
import type { AppNavigation } from "@lework/app-ui";
import {
	createContext,
	type ReactNode,
	useCallback,
	useContext,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import { useControlApi } from "../context";
import type { SessionRef } from "../projects/model";
import { markRead, readWatermarks } from "../read-state";
import { affectsOverview, overviewStatesByNode } from "../session-state";
import {
	type ConsoleSelection,
	clearPersistedSelection,
	persistSelection,
	readPersistedSelection,
} from "../sessions/selection-storage";
import { useSessionArchive } from "../sessions/use-session-archive";
import { useWorkspaceSessions } from "../sessions/use-workspace-sessions";
import type {
	ControlEvent,
	NodeView,
	OverviewNode,
	ProjectSummary,
	Session,
	SessionState,
} from "../types";
import { useControlEvents } from "../use-control-events";
import { consoleRoutes, consoleSessionPath, workspacePath } from "./routes";

const CONSOLE_PATH = consoleRoutes.workspacesConsole;
const REFRESH_DEBOUNCE_MS = 250;

export type { ConsoleSelection };

export interface ConsoleWorkspace {
	nodes: NodeView[];
	projects: ProjectSummary[];
	sessions: SessionRef[];
	overview: OverviewNode[];
	loading: { nodes: boolean; sessions: boolean };
	errors: { nodes: string | null; projects: string | null; sessions: string | null };

	selection: ConsoleSelection | null;
	selectedNode: NodeView | null;
	selectedSession: Session | null;
	selectSession: (nodeID: string, sessionID: string) => void;
	syncRouteSelection: (nodeID?: string | null, sessionID?: string | null) => void;
	ensureSelection: () => void;

	unreadOf: (nodeID: string, sessionID: string, updatedAt: string | undefined) => boolean;
	stateOf: (nodeID: string, sessionID: string) => SessionState | undefined;
	pendingOf: (nodeID: string, sessionID: string) => number;
	archivedOf: (nodeID: string, sessionID: string) => boolean;
	markedArchivedOf: (nodeID: string, sessionID: string) => boolean;
	toggleArchived: (nodeID: string, sessionID: string) => void;
	refresh: () => void;

	events: {
		connected: boolean;
		subscribe: (listener: (event: ControlEvent) => void) => () => void;
		resyncTick: number;
	};

	openNewTask: () => void;
	openProject: (key: string) => void;
}

const ConsoleWorkspaceContext = createContext<ConsoleWorkspace | null>(null);

function errorMessage(error: unknown, fallback: string): string {
	return error instanceof Error ? error.message : fallback;
}

/**
 * ConsoleWorkspaceProvider 持有侧栏在每一页都需要的数据。
 *
 * 放在 ConsoleShell 里而不是各页面里：侧栏常驻，数据也必须跨越路由存活；
 * 消息、权限等只属于当前会话的数据仍留在 ControlConsole。
 */
export function ConsoleWorkspaceProvider({
	navigation,
	onOpenProject,
	children,
}: {
	navigation?: AppNavigation;
	onOpenProject?: (key: string) => void;
	children: ReactNode;
}) {
	const { client } = useControlApi();
	const [nodes, setNodes] = useState<NodeView[]>([]);
	const [nodesLoading, setNodesLoading] = useState(true);
	const [nodesError, setNodesError] = useState<string | null>(null);
	const [projects, setProjects] = useState<ProjectSummary[]>([]);
	const [projectsError, setProjectsError] = useState<string | null>(null);
	const [overview, setOverview] = useState<OverviewNode[]>([]);
	const [watermarks, setWatermarks] = useState<Watermarks>({});
	const [selection, setSelection] = useState<ConsoleSelection | null>(null);
	const [resyncTick, setResyncTick] = useState(0);

	const refreshNodesRef = useRef<() => Promise<void>>(async () => undefined);
	const refreshProjectsRef = useRef<() => Promise<void>>(async () => undefined);
	const refreshOverviewRef = useRef<() => Promise<void>>(async () => undefined);
	const selectionRef = useRef<ConsoleSelection | null>(null);
	selectionRef.current = selection;

	const refreshNodes = useCallback(async () => {
		try {
			const result = await client.listNodes();
			setNodes(result);
			setNodesError(null);
		} catch (error) {
			setNodesError(errorMessage(error, "无法加载节点"));
		} finally {
			setNodesLoading(false);
		}
	}, [client.listNodes]);

	const refreshProjects = useCallback(async () => {
		try {
			setProjects(await client.listProjects());
			setProjectsError(null);
		} catch (error) {
			setProjectsError(errorMessage(error, "无法加载项目"));
		}
	}, [client.listProjects]);

	const refreshOverview = useCallback(async () => {
		try {
			setOverview(await client.getOverview());
		} catch {
			// 状态底色不是关键路径：断线期间沿用旧值，重连后对账。
		}
	}, [client.getOverview]);

	refreshNodesRef.current = refreshNodes;
	refreshProjectsRef.current = refreshProjects;
	refreshOverviewRef.current = refreshOverview;

	useEffect(() => {
		void refreshNodes();
	}, [refreshNodes]);

	useEffect(() => {
		void refreshProjects();
	}, [refreshProjects]);

	useEffect(() => {
		void refreshOverview();
	}, [refreshOverview]);

	useEffect(() => {
		const timer = setInterval(() => void refreshNodesRef.current(), 15_000);
		return () => clearInterval(timer);
	}, []);

	// 已读水位只在挂载时读一次，避免 SSR 与客户端首帧不一致。
	useEffect(() => {
		setWatermarks(readWatermarks());
		setSelection(readPersistedSelection());
	}, []);

	const onlineNodeIDs = useMemo(
		() => nodes.filter((node) => node.connected).map((node) => node.id),
		[nodes],
	);
	const {
		sessions,
		loading: sessionsLoading,
		loadedKey: sessionsLoadedKey,
		error: sessionsError,
		refresh: workspaceRefresh,
	} = useWorkspaceSessions(client, onlineNodeIDs);
	const archive = useSessionArchive(client);
	const { isArchived, isMarkedArchived, setArchived, reload: reloadArchive } = archive;

	const sessionsKey = onlineNodeIDs.join(",");
	// 会话列表为空的那一帧 loadedKey 还停留在上一个节点集合，不能据此判定会话已删除。
	const sessionsReady = !sessionsLoading && sessionsKey !== "" && sessionsLoadedKey === sessionsKey;
	// 刚新建的会话跳转时列表还没刷新；先重拉一次再判定「已删除」，避免选中被旧列表清掉。
	const missingSelection = useRef<string | null>(null);

	// 持久化选中必须等节点与会话都到位才能校验，否则会被空列表提前清掉。
	useEffect(() => {
		if (nodesLoading || !selection) return;
		const node = nodes.find((item) => item.id === selection.nodeID);
		if (!node || !node.connected) {
			missingSelection.current = null;
			setSelection(null);
			clearPersistedSelection();
			return;
		}
		if (!sessionsReady) return;
		const sessionExists = sessions.some(
			(item) => item.nodeID === selection.nodeID && item.session.id === selection.sessionID,
		);
		if (sessionExists) {
			missingSelection.current = null;
			return;
		}
		const key = `${selection.nodeID}/${selection.sessionID}`;
		if (missingSelection.current !== key) {
			missingSelection.current = key;
			workspaceRefresh();
			return;
		}
		missingSelection.current = null;
		setSelection(null);
		clearPersistedSelection();
	}, [nodesLoading, sessionsReady, nodes, sessions, selection, workspaceRefresh]);

	const updateSelection = useCallback((next: ConsoleSelection | null) => {
		setSelection(next);
		if (next) persistSelection(next);
		else clearPersistedSelection();
	}, []);

	const selectSession = useCallback(
		(nodeID: string, sessionID: string) => {
			setWatermarks((current) => markRead(current, nodeID, sessionID));
			updateSelection({ nodeID, sessionID });
			if (navigation?.currentPath !== CONSOLE_PATH) {
				navigation?.goToPath?.(consoleSessionPath(nodeID, sessionID));
			}
		},
		[navigation, updateSelection],
	);

	const syncRouteSelection = useCallback(
		(nodeID?: string | null, sessionID?: string | null) => {
			if (!nodeID || !sessionID) return;
			const current = selectionRef.current;
			if (current?.nodeID === nodeID && current.sessionID === sessionID) return;
			const next = { nodeID, sessionID };
			// 先同步到 ref：URL effect 与本次 effect 同批运行，读 state 会拿到旧选中。
			selectionRef.current = next;
			updateSelection(next);
		},
		[updateSelection],
	);

	const ensureSelection = useCallback(() => {
		if (navigation?.currentPath !== CONSOLE_PATH) return;
		if (selectionRef.current) return;
		if (nodesLoading || sessionsLoading || sessions.length === 0) return;

		const active = sessions.filter((item) => !isArchived(item.nodeID, item.session.id));
		const pool = active.length > 0 ? active : sessions;
		const latest = [...pool].sort(
			(left, right) =>
				Date.parse(right.session.updatedAt ?? "") - Date.parse(left.session.updatedAt ?? ""),
		)[0];
		if (!latest) return;
		updateSelection({ nodeID: latest.nodeID, sessionID: latest.session.id });
	}, [
		isArchived,
		navigation?.currentPath,
		nodesLoading,
		sessionsLoading,
		sessions,
		updateSelection,
	]);

	const selectedNode = useMemo(
		() => (selection ? (nodes.find((node) => node.id === selection.nodeID) ?? null) : null),
		[nodes, selection],
	);
	const selectedSession = useMemo(() => {
		if (!selection) return null;
		return (
			sessions.find(
				(item) => item.nodeID === selection.nodeID && item.session.id === selection.sessionID,
			)?.session ?? null
		);
	}, [sessions, selection]);

	// 控制台内选中会话只替换地址，避免每一次点选都塞进一条历史记录。
	const lastWrittenPath = useRef<string | null>(null);
	useEffect(() => {
		if (navigation?.currentPath !== CONSOLE_PATH) {
			lastWrittenPath.current = null;
			return;
		}
		const next = selectionRef.current
			? consoleSessionPath(selectionRef.current.nodeID, selectionRef.current.sessionID)
			: CONSOLE_PATH;
		if (lastWrittenPath.current === next) return;
		lastWrittenPath.current = next;
		if (navigation.replacePath) navigation.replacePath(next);
		else if (typeof window !== "undefined") window.history.replaceState(null, "", next);
	}, [navigation, navigation?.currentPath, selection]);

	const sessionStates = useMemo(() => overviewStatesByNode(overview), [overview]);

	const unreadOf = useCallback(
		(nodeID: string, sessionID: string, updatedAt: string | undefined) =>
			isUnread(updatedAt, watermarks[watermarkKey(nodeID, sessionID)], Date.now()),
		[watermarks],
	);

	const stateOf = useCallback(
		(nodeID: string, sessionID: string) => sessionStates[nodeID]?.[sessionID],
		[sessionStates],
	);

	const pendingOf = useCallback(
		(nodeID: string, sessionID: string) => {
			const row = overview
				.find((node) => node.node_id === nodeID)
				?.sessions.find((session) => session.session_id === sessionID);
			return row ? row.pending_permissions + (row.pending_forms ?? 0) : 0;
		},
		[overview],
	);

	const toggleArchived = useCallback(
		(nodeID: string, sessionID: string) => {
			void setArchived(nodeID, sessionID, !isMarkedArchived(nodeID, sessionID));
		},
		[isMarkedArchived, setArchived],
	);

	const refresh = useCallback(() => {
		void refreshProjectsRef.current();
		void refreshOverviewRef.current();
		workspaceRefresh();
		reloadArchive();
	}, [reloadArchive, workspaceRefresh]);

	const listenersRef = useRef(new Set<(event: ControlEvent) => void>());
	const subscribe = useCallback((listener: (event: ControlEvent) => void) => {
		listenersRef.current.add(listener);
		return () => {
			listenersRef.current.delete(listener);
		};
	}, []);

	const overviewTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
	const sessionsTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
	const nodesTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

	const handleEvent = useCallback(
		(event: ControlEvent) => {
			for (const listener of listenersRef.current) listener(event);

			if (event.type.startsWith("node.")) {
				if (nodesTimer.current) clearTimeout(nodesTimer.current);
				nodesTimer.current = setTimeout(() => void refreshNodesRef.current(), REFRESH_DEBOUNCE_MS);
			}
			if (affectsOverview(event.type)) {
				if (overviewTimer.current) clearTimeout(overviewTimer.current);
				overviewTimer.current = setTimeout(
					() => void refreshOverviewRef.current(),
					REFRESH_DEBOUNCE_MS,
				);
			}
			if (
				event.type === "session.created" ||
				event.type === "session.updated" ||
				event.type === "session.deleted" ||
				event.type === "session.forked"
			) {
				if (sessionsTimer.current) clearTimeout(sessionsTimer.current);
				sessionsTimer.current = setTimeout(workspaceRefresh, REFRESH_DEBOUNCE_MS);
			}
		},
		[workspaceRefresh],
	);

	const resync = useCallback(() => {
		void refreshNodesRef.current();
		void refreshOverviewRef.current();
		void refreshProjectsRef.current();
		workspaceRefresh();
		reloadArchive();
		setResyncTick((value) => value + 1);
	}, [reloadArchive, workspaceRefresh]);

	const { connected } = useControlEvents(handleEvent, resync);

	// 流刚恢复时事件可能已经断档，先对账一次再继续增量。
	const wasConnected = useRef(false);
	useEffect(() => {
		if (connected && !wasConnected.current) resync();
		wasConnected.current = connected;
	}, [connected, resync]);

	// 断线期间靠轮询兜底，侧栏不能只等 SSE。
	useEffect(() => {
		if (connected) return;
		const timer = setInterval(() => {
			workspaceRefresh();
			void refreshOverviewRef.current();
		}, 20_000);
		return () => clearInterval(timer);
	}, [connected, workspaceRefresh]);

	useEffect(() => {
		return () => {
			if (overviewTimer.current) clearTimeout(overviewTimer.current);
			if (sessionsTimer.current) clearTimeout(sessionsTimer.current);
			if (nodesTimer.current) clearTimeout(nodesTimer.current);
		};
	}, []);

	const openNewTask = useCallback(() => navigation?.goToRoute("chat"), [navigation]);
	const openProject = useCallback(
		(key: string) => {
			if (onOpenProject) {
				onOpenProject(key);
				return;
			}
			navigation?.goToPath?.(workspacePath(key));
		},
		[navigation, onOpenProject],
	);

	const events = useMemo(
		() => ({ connected, subscribe, resyncTick }),
		[connected, resyncTick, subscribe],
	);

	const value = useMemo<ConsoleWorkspace>(
		() => ({
			nodes,
			projects,
			sessions,
			overview,
			loading: { nodes: nodesLoading, sessions: sessionsLoading },
			errors: { nodes: nodesError, projects: projectsError, sessions: sessionsError },
			selection,
			selectedNode,
			selectedSession,
			selectSession,
			syncRouteSelection,
			ensureSelection,
			unreadOf,
			stateOf,
			pendingOf,
			archivedOf: isArchived,
			markedArchivedOf: isMarkedArchived,
			toggleArchived,
			refresh,
			events,
			openNewTask,
			openProject,
		}),
		[
			ensureSelection,
			events,
			isArchived,
			isMarkedArchived,
			nodes,
			nodesError,
			nodesLoading,
			openNewTask,
			openProject,
			overview,
			pendingOf,
			projects,
			projectsError,
			refresh,
			selectedNode,
			selectedSession,
			selection,
			sessions,
			sessionsError,
			sessionsLoading,
			selectSession,
			stateOf,
			syncRouteSelection,
			toggleArchived,
			unreadOf,
		],
	);

	return (
		<ConsoleWorkspaceContext.Provider value={value}>{children}</ConsoleWorkspaceContext.Provider>
	);
}

export function useConsoleWorkspace(): ConsoleWorkspace {
	const value = useContext(ConsoleWorkspaceContext);
	if (!value) throw new Error("ConsoleWorkspaceProvider is missing");
	return value;
}
