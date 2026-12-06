"use client";

import { isUnread, type Watermarks, watermarkKey } from "@lework/api";
import { useSidebarSlot } from "@lework/app-ui/sidebar-slot";
import { useIsMobile } from "@lework/ui/hooks/use-mobile";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { sendWithAttachments } from "./attachments";
import { useCacheStatus } from "./cache/use-cache-status";
import { useCatalog } from "./catalog/use-catalog";
import { isCompletionEvent, playCompletionSound } from "./completion-sound";
import { SessionPanel } from "./components/session-panel";
import { SessionSidebar } from "./components/session-sidebar";
import { useControlApi } from "./context";
import { sessionEngine } from "./engines";
import { notifyCompletion, resetNotificationBadge } from "./notifications";
import { markRead, readWatermarks } from "./read-state";
import { affectsOverview, overviewStatesByNode } from "./session-state";
import { useSessionArchive } from "./sessions/use-session-archive";
import { useWorkspaceSessions } from "./sessions/use-workspace-sessions";
import type {
	ControlEvent,
	FormAnswerValue,
	Message,
	NodeView,
	OverviewNode,
	PendingForm,
	PermissionRequest,
	ProjectSummary,
	Session,
} from "./types";
import { parseForm } from "./types";
import { useControlEvents } from "./use-control-events";

function errorMessage(error: unknown, fallback: string): string {
	return error instanceof Error ? error.message : fallback;
}

// mergeMessages keeps already-loaded older history while letting the newest
// page replace tool/output state for messages it contains.
function mergeMessages(base: Message[], incoming: Message[]): Message[] {
	const byID = new Map(incoming.map((message) => [message.id, message]));
	const merged = base.map((message) => byID.get(message.id) ?? message);
	const known = new Set(merged.map((message) => message.id));
	for (const message of incoming) {
		if (!known.has(message.id)) merged.push(message);
	}
	return merged;
}

function permissionFromEvent(event: ControlEvent): PermissionRequest | null {
	if (!event.data || typeof event.data !== "object") return null;
	const data = event.data as Partial<PermissionRequest>;
	if (!data.id || !data.action) return null;
	return {
		id: data.id,
		sessionID: data.sessionID || event.session_id || "",
		action: data.action,
		resources: Array.isArray(data.resources) ? data.resources : [],
		message: data.message ?? null,
	};
}

export interface ControlConsoleProps {
	/** 优先选中的节点；不存在或未连接时回落到默认选择。 */
	initialNodeID?: string | null;
	/** 初始选中的会话（来自审批聚合的深链）。 */
	initialSessionID?: string | null;
	/** 宿主接管「新任务」入口时提供；未提供则侧栏隐藏该按钮。 */
	onNewTask?: () => void;
	/** 宿主接管项目页跳转时提供；未提供则项目名不可点。 */
	onOpenProject?: (key: string) => void;
}

/**
 * ControlConsole 是 OpenCode 控制台的完整会话界面。
 *
 * 控制面内嵌页与 PC 的会话深链共用它：节点、会话、消息、审批、Diff、文件、
 * 终端的行为只有这一份实现，宿主只通过 `ControlApiProvider` 提供客户端与
 * 传输地址。页面级差异（深链选中、侧栏跳转）通过 props 注入。
 */
export function ControlConsole({
	initialNodeID,
	initialSessionID,
	onNewTask,
	onOpenProject,
}: ControlConsoleProps = {}) {
	const { client, cache } = useControlApi();
	const offline = useCacheStatus(cache).offline;
	const { isArchived, isMarkedArchived, setArchived, reload } = useSessionArchive(client);
	const [nodes, setNodes] = useState<NodeView[]>([]);
	const [nodesLoading, setNodesLoading] = useState(true);
	const [nodesError, setNodesError] = useState<string | null>(null);
	const [selectedNodeID, setSelectedNodeID] = useState<string | null>(null);
	const [projects, setProjects] = useState<ProjectSummary[]>([]);
	const [projectsError, setProjectsError] = useState<string | null>(null);

	const [sessions, setSessions] = useState<Session[]>([]);
	const [sessionsError, setSessionsError] = useState<string | null>(null);
	const [watermarks, setWatermarks] = useState<Watermarks>({});
	const [sessionsRefresh, setSessionsRefresh] = useState(0);
	const [selectedSessionID, setSelectedSessionID] = useState<string | null>(
		initialSessionID ?? null,
	);

	const [messages, setMessages] = useState<Message[]>([]);
	const [messagesLoading, setMessagesLoading] = useState(false);
	const [messagesError, setMessagesError] = useState<string | null>(null);
	const [messagesRefresh, setMessagesRefresh] = useState(0);
	const [nextCursor, setNextCursor] = useState<string | null>(null);
	const [loadingOlder, setLoadingOlder] = useState(false);
	const [permissions, setPermissions] = useState<PermissionRequest[]>([]);
	const [permissionsRefresh, setPermissionsRefresh] = useState(0);
	const [forms, setForms] = useState<PendingForm[]>([]);
	const [formsRefresh, setFormsRefresh] = useState(0);
	// 会话执行状态以服务端总览投影为准，列表只消费快照，不自己维护状态机。
	const [overview, setOverview] = useState<OverviewNode[]>([]);
	const [interrupting, setInterrupting] = useState(false);
	// 手机端单栏：先在节点/会话列表，选中会话后切到会话面板；桌面端忽略该状态。
	const [mobilePane, setMobilePane] = useState<"list" | "session">("list");
	const isMobile = useIsMobile();
	// Shell 的侧栏提供列表挂载点；没有宿主（测试、独立嵌入）时退回内联栏。
	const sidebarSlot = useSidebarSlot();

	// 宿主地址变化（例如点朗读提示条跳回原文）要同步选中项：侧栏点击只改内部状态。
	const lastInitialNodeID = useRef(initialNodeID);
	useEffect(() => {
		if (initialNodeID === lastInitialNodeID.current) return;
		lastInitialNodeID.current = initialNodeID;
		if (initialNodeID) setSelectedNodeID(initialNodeID);
	}, [initialNodeID]);

	const lastInitialSessionID = useRef(initialSessionID);
	useEffect(() => {
		if (initialSessionID === lastInitialSessionID.current) return;
		lastInitialSessionID.current = initialSessionID;
		if (!initialSessionID) return;
		setSelectedSessionID(initialSessionID);
		setMobilePane("session");
	}, [initialSessionID]);

	// 已读水位只在挂载时读一次，避免 SSR 与客户端首帧不一致。
	useEffect(() => setWatermarks(readWatermarks()), []);

	const selectedNode = useMemo(
		() => nodes.find((node) => node.id === selectedNodeID) ?? null,
		[nodes, selectedNodeID],
	);
	const selectedSession = useMemo(
		() => sessions.find((session) => session.id === selectedSessionID) ?? null,
		[sessions, selectedSessionID],
	);
	const { catalog, loading: catalogLoading } = useCatalog(
		client,
		selectedNodeID ?? "",
		selectedSession?.directory,
		selectedSession ? sessionEngine(selectedSession) === "opencode" : false,
	);

	const messagesTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
	const sessionsTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
	const overviewTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

	// 项目列表只用于侧栏分组，失败时页面其余部分照常工作。
	const refreshProjects = useCallback(async () => {
		try {
			setProjects(await client.listProjects());
			setProjectsError(null);
		} catch (error) {
			setProjectsError(errorMessage(error, "无法加载项目"));
		}
	}, [client.listProjects]);

	useEffect(() => {
		void refreshProjects();
	}, [refreshProjects]);

	// 概览只影响会话行的背景，失败时保留上一份快照，不打断会话操作。
	const refreshOverview = useCallback(async () => {
		try {
			setOverview(await client.getOverview());
		} catch {
			// 状态底色不是关键路径：断线期间沿用旧值，重连后 resync 会对账。
		}
	}, [client.getOverview]);

	useEffect(() => {
		void refreshOverview();
	}, [refreshOverview]);

	const refreshNodes = useCallback(async () => {
		try {
			const result = await client.listNodes();
			setNodes(result);
			setNodesError(null);
			setSelectedNodeID((current) => {
				if (current && result.some((node) => node.id === current)) return current;
				if (initialNodeID && result.some((node) => node.id === initialNodeID)) return initialNodeID;
				return (result.find((node) => node.connected) ?? result[0])?.id ?? null;
			});
		} catch (error) {
			setNodesError(errorMessage(error, "无法加载节点"));
		} finally {
			setNodesLoading(false);
		}
	}, [client.listNodes, initialNodeID]);

	useEffect(() => {
		void refreshNodes();
	}, [refreshNodes]);

	useEffect(() => {
		const timer = setInterval(() => void refreshNodes(), 15_000);
		return () => clearInterval(timer);
	}, [refreshNodes]);

	// 跨节点会话供侧栏分组；只拉在线节点的会话，离线节点没有缓存快照。
	const onlineNodeIDs = useMemo(
		() => nodes.filter((node) => node.connected).map((node) => node.id),
		[nodes],
	);
	const {
		sessions: workspaceSessions,
		loading: workspaceLoading,
		error: workspaceError,
		refresh: workspaceRefresh,
	} = useWorkspaceSessions(client, onlineNodeIDs);

	// The token is an intentional trigger; the effect body reads the latest IDs.
	// biome-ignore lint/correctness/useExhaustiveDependencies: sessionsRefresh forces a refetch
	useEffect(() => {
		if (!selectedNodeID) {
			setSessions([]);
			setSelectedSessionID(null);
			return;
		}
		let cancelled = false;
		setSessionsError(null);
		client
			.listSessions(selectedNodeID)
			.then((result) => {
				if (cancelled) return;
				setSessions(result);
				setSelectedSessionID((current) => {
					if (current && result.some((session) => session.id === current)) return current;
					if (initialSessionID && result.some((session) => session.id === initialSessionID)) {
						return initialSessionID;
					}
					return result[0]?.id ?? null;
				});
			})
			.catch((error: unknown) => {
				if (!cancelled) setSessionsError(errorMessage(error, "无法加载会话"));
			});
		return () => {
			cancelled = true;
		};
	}, [initialSessionID, selectedNodeID, sessionsRefresh]);

	// 事件没有重放：选中会话先用快照补齐，再把事件新增的卡片并入。
	// biome-ignore lint/correctness/useExhaustiveDependencies: permissionsRefresh forces a refetch
	useEffect(() => {
		if (!selectedNodeID || !selectedSessionID) {
			setPermissions([]);
			return;
		}
		let cancelled = false;
		const sessionID = selectedSessionID;
		client
			.listPermissions(selectedNodeID, sessionID)
			.then((snapshot) => {
				if (cancelled) return;
				setPermissions((current) => {
					// 快照是权威列表；保留请求期间到达的事件卡片，避免漏掉新审批。
					const merged = new Map(current.map((item) => [item.id, item]));
					for (const item of snapshot) merged.set(item.id, item);
					return [...merged.values()];
				});
			})
			.catch(() => {
				// 旧版 OpenCode 没有该端点时降级为纯事件模式，不阻塞会话。
			});
		return () => {
			cancelled = true;
		};
	}, [selectedNodeID, selectedSessionID, permissionsRefresh]);

	// 事件没有重放：选中会话先用表单快照补齐，再把事件新增的卡片并入。
	// 旧控制面/旧节点没有该端点时按空表单处理，不影响会话本身。
	// biome-ignore lint/correctness/useExhaustiveDependencies: formsRefresh forces a refetch
	useEffect(() => {
		if (!selectedNodeID || !selectedSessionID) {
			setForms([]);
			return;
		}
		let cancelled = false;
		const sessionID = selectedSessionID;
		client
			.listPendingForms(selectedNodeID, sessionID)
			.then((snapshot) => {
				if (cancelled) return;
				setForms((current) => {
					// 快照是权威列表；保留请求期间到达的事件卡片，避免漏掉新表单。
					const merged = new Map(current.map((item) => [item.id, item]));
					for (const item of snapshot) merged.set(item.id, item);
					return [...merged.values()];
				});
			})
			.catch(() => {
				// 旧版节点没有表单接口时降级为纯事件模式，不阻塞会话。
			});
		return () => {
			cancelled = true;
		};
	}, [selectedNodeID, selectedSessionID, formsRefresh]);

	// 切换会话时清空旧消息与旧审批；审批必须跟着它原来的节点/会话走。
	// biome-ignore lint/correctness/useExhaustiveDependencies: reset history when the selection changes
	useEffect(() => {
		setMessages([]);
		setPermissions([]);
		setForms([]);
		setNextCursor(null);
		setLoadingOlder(false);
	}, [selectedNodeID, selectedSessionID]);

	// The token is an intentional trigger; the effect body reads the latest IDs.
	// biome-ignore lint/correctness/useExhaustiveDependencies: messagesRefresh forces a refetch
	useEffect(() => {
		if (!selectedNodeID || !selectedSessionID) {
			setMessages([]);
			setNextCursor(null);
			return;
		}
		let cancelled = false;
		setMessagesLoading(true);
		setMessagesError(null);
		client
			.listMessages(selectedNodeID, selectedSessionID)
			.then((page) => {
				if (cancelled) return;
				setMessages((current) => mergeMessages(current, page.messages));
				setNextCursor(page.next ?? null);
			})
			.catch((error: unknown) => {
				if (!cancelled) setMessagesError(errorMessage(error, "无法加载消息"));
			})
			.finally(() => {
				if (!cancelled) setMessagesLoading(false);
			});
		return () => {
			cancelled = true;
		};
	}, [selectedNodeID, selectedSessionID, messagesRefresh]);

	const loadOlder = async () => {
		if (!selectedNodeID || !selectedSessionID || !nextCursor || loadingOlder) return;
		setLoadingOlder(true);
		setMessagesError(null);
		try {
			const page = await client.listMessages(selectedNodeID, selectedSessionID, nextCursor);
			setMessages((current) => {
				const known = new Set(current.map((message) => message.id));
				const older = page.messages.filter((message) => !known.has(message.id));
				return [...older, ...current];
			});
			setNextCursor(page.next ?? null);
		} catch (error) {
			setMessagesError(errorMessage(error, "无法加载更早的消息"));
		} finally {
			setLoadingOlder(false);
		}
	};

	useEffect(() => {
		return () => {
			if (messagesTimer.current) clearTimeout(messagesTimer.current);
			if (sessionsTimer.current) clearTimeout(sessionsTimer.current);
			if (overviewTimer.current) clearTimeout(overviewTimer.current);
		};
	}, []);

	const handleEvent = (event: ControlEvent) => {
		if (isCompletionEvent(event.type)) {
			// 子会话完成不响：主会话这一轮可能还在跑，提前提醒会误导（与移动端一致）。
			const childSession = overview
				.find((node) => node.node_id === event.node_id)
				?.sessions.some((session) => session.session_id === event.session_id && session.parent_id);
			if (!childSession) {
				const key = `${event.node_id}:${event.session_id ?? ""}:${event.type}`;
				playCompletionSound(key);
				notifyCompletion(
					event.type === "session.execution.failed" ? "任务执行失败" : "任务执行完成",
					"点击回到 Lework 查看结果",
					key,
				);
			}
		}
		// 概览由服务端投影：客户端只防抖重拉，避免复制一份状态机。
		if (affectsOverview(event.type)) {
			if (overviewTimer.current) clearTimeout(overviewTimer.current);
			overviewTimer.current = setTimeout(() => {
				void refreshOverview();
			}, 400);
		}
		if (event.type.startsWith("form.")) {
			if (event.type === "form.created") {
				const form = parseForm(event);
				if (!form) return;
				// global 表单不属于任何会话，由节点视图处理，不进入会话卡片。
				if (form.session_id === "global") return;
				if (form.session_id === selectedSessionID) {
					setForms((current) =>
						current.some((item) => item.id === form.id) ? current : [...current, form],
					);
				}
				return;
			}
			const raised =
				event.data && typeof event.data === "object"
					? (event.data as { id?: string }).id
					: undefined;
			if (raised) {
				setForms((current) => current.filter((item) => item.id !== raised));
			}
			return;
		}
		if (event.type === "permission.asked") {
			const permission = permissionFromEvent(event);
			if (!permission) return;
			const sessionID = permission.sessionID || event.session_id || "";
			if (sessionID && sessionID === selectedSessionID) {
				setPermissions((current) =>
					current.some((item) => item.id === permission.id) ? current : [...current, permission],
				);
			}
			return;
		}
		if (event.type === "permission.replied" || event.type === "permission.resolved") {
			// V2 的已决事件用 requestID 指向原请求，没有 id 字段。
			const data =
				event.data && typeof event.data === "object"
					? (event.data as { requestID?: string; id?: string })
					: undefined;
			const id = data?.requestID ?? data?.id;
			if (id) {
				setPermissions((current) => current.filter((item) => item.id !== id));
			}
			return;
		}
		// 任意节点的会话增改都要刷新：选中节点的列表可能变化，侧栏也要重新分组。
		if (event.type === "session.updated" || event.type === "session.created") {
			if (sessionsTimer.current) clearTimeout(sessionsTimer.current);
			sessionsTimer.current = setTimeout(() => {
				setSessionsRefresh((value) => value + 1);
				workspaceRefresh();
			}, 500);
		}
		if (!selectedSessionID || event.session_id !== selectedSessionID) return;

		if (messagesTimer.current) clearTimeout(messagesTimer.current);
		messagesTimer.current = setTimeout(() => setMessagesRefresh((value) => value + 1), 250);
	};

	const resync = useCallback(() => {
		void refreshNodes();
		void refreshOverview();
		void refreshProjects();
		workspaceRefresh();
		setSessionsRefresh((value) => value + 1);
		setMessagesRefresh((value) => value + 1);
		setPermissionsRefresh((value) => value + 1);
		setFormsRefresh((value) => value + 1);
		reload();
	}, [refreshNodes, refreshOverview, refreshProjects, workspaceRefresh, reload]);

	const { connected } = useControlEvents(handleEvent, resync);

	// 回到页面就清掉标题角标：用户已经能看到结果了。
	useEffect(() => {
		const reset = () => {
			if (!document.hidden) resetNotificationBadge();
		};
		window.addEventListener("focus", reset);
		document.addEventListener("visibilitychange", reset);
		return () => {
			window.removeEventListener("focus", reset);
			document.removeEventListener("visibilitychange", reset);
		};
	}, []);

	// 流刚恢复时事件可能已经断档，先对账一次再继续增量。
	const wasConnected = useRef(false);
	useEffect(() => {
		if (connected && !wasConnected.current) resync();
		wasConnected.current = connected;
	}, [connected, resync]);

	// SSE 不可用时（反代缓冲、断线重连）用轮询兜底，保证对话仍能推进。
	useEffect(() => {
		if (connected) return;
		const timer = setInterval(() => {
			if (selectedSessionID) setMessagesRefresh((value) => value + 1);
		}, 5_000);
		return () => clearInterval(timer);
	}, [connected, selectedSessionID]);

	useEffect(() => {
		if (connected) return;
		if (!selectedNodeID) return;
		const timer = setInterval(() => setSessionsRefresh((value) => value + 1), 15_000);
		return () => clearInterval(timer);
	}, [connected, selectedNodeID]);

	// 侧栏的跨节点会话单独兜底轮询，否则断线时别的节点的新会话永远不出现。
	useEffect(() => {
		if (connected) return;
		const timer = setInterval(() => {
			if (selectedSessionID) setSessionsRefresh((value) => value + 1);
			workspaceRefresh();
		}, 20_000);
		return () => clearInterval(timer);
	}, [connected, selectedSessionID, workspaceRefresh]);

	// 手机端会话页是 pushState 出来的虚拟层级，系统返回键应回到列表而不是退出。
	useEffect(() => {
		if (!isMobile) return;
		const onPopState = () => setMobilePane("list");
		window.addEventListener("popstate", onPopState);
		return () => window.removeEventListener("popstate", onPopState);
	}, [isMobile]);

	const openSessionPane = (sessionID: string) => {
		setSelectedSessionID(sessionID);
		setMobilePane("session");
		if (isMobile) window.history.pushState({ leworkPane: "session" }, "");
	};

	const closeSessionPane = () => {
		if (typeof window !== "undefined" && window.history.state?.leworkPane === "session") {
			window.history.back();
			return;
		}
		setMobilePane("list");
	};

	const send = async (text: string, files: File[]) => {
		if (!selectedNodeID || !selectedSessionID) throw new Error("没有选择会话");
		const directory = selectedSession?.directory;
		if (!directory) throw new Error("会话没有工作目录");
		await sendWithAttachments(
			client,
			selectedNodeID,
			selectedSessionID,
			directory,
			text,
			typeof crypto !== "undefined" && crypto.randomUUID
				? crypto.randomUUID()
				: `${Date.now()}-${Math.random()}`,
			files,
		);
		if (isMarkedArchived(selectedNodeID, selectedSessionID)) {
			await setArchived(selectedNodeID, selectedSessionID, false);
		}
		setMessagesRefresh((value) => value + 1);
		setSessionsRefresh((value) => value + 1);
	};

	const sendCommand = async (name: string, text: string, files: File[]) => {
		if (!selectedNodeID || !selectedSessionID) throw new Error("没有选择会话");
		const directory = selectedSession?.directory;
		if (!directory) throw new Error("会话没有工作目录");
		await sendWithAttachments(
			client,
			selectedNodeID,
			selectedSessionID,
			directory,
			text,
			"",
			files,
			name,
		);
		if (isMarkedArchived(selectedNodeID, selectedSessionID)) {
			await setArchived(selectedNodeID, selectedSessionID, false);
		}
		setMessagesRefresh((value) => value + 1);
		setSessionsRefresh((value) => value + 1);
	};

	const interrupt = async () => {
		if (!selectedNodeID || !selectedSessionID) return;
		setInterrupting(true);
		try {
			await client.interruptSession(selectedNodeID, selectedSessionID);
			setMessagesRefresh((value) => value + 1);
		} catch {
			// The button is best-effort; the SSE refresh will reconcile state.
		} finally {
			setInterrupting(false);
		}
	};

	const resolvePermission = async (
		permission: PermissionRequest,
		decision: "once" | "always" | "reject",
		message?: string,
	) => {
		if (!selectedNodeID || !selectedSessionID) throw new Error("没有选择会话");
		await client.replyPermission(
			selectedNodeID,
			selectedSessionID,
			permission.id,
			decision,
			message,
		);
		setPermissions((current) => current.filter((item) => item.id !== permission.id));
		setMessagesRefresh((value) => value + 1);
	};

	const replyForm = async (form: PendingForm, answer: Record<string, FormAnswerValue>) => {
		if (!selectedNodeID || !selectedSessionID) throw new Error("没有选择会话");
		try {
			await client.replyForm(selectedNodeID, selectedSessionID, form.id, answer);
		} catch (caught) {
			// 失败后重拉，避免本地卡片与 OpenCode 的真实状态分叉。
			setFormsRefresh((value) => value + 1);
			throw caught;
		}
		setForms((current) => current.filter((item) => item.id !== form.id));
		setMessagesRefresh((value) => value + 1);
	};

	const cancelForm = async (form: PendingForm) => {
		if (!selectedNodeID || !selectedSessionID) throw new Error("没有选择会话");
		try {
			await client.cancelForm(selectedNodeID, selectedSessionID, form.id);
		} catch (caught) {
			setFormsRefresh((value) => value + 1);
			throw caught;
		}
		setForms((current) => current.filter((item) => item.id !== form.id));
		setMessagesRefresh((value) => value + 1);
	};

	const refresh = () => {
		void refreshOverview();
		workspaceRefresh();
		setSessionsRefresh((value) => value + 1);
		setMessagesRefresh((value) => value + 1);
		setPermissionsRefresh((value) => value + 1);
		setFormsRefresh((value) => value + 1);
	};

	const sessionStates = useMemo(() => overviewStatesByNode(overview), [overview]);

	const topError = nodesError || projectsError || sessionsError || messagesError || workspaceError;

	const renderSidebar = (embedded: boolean) => (
		<SessionSidebar
			projects={projects}
			sessions={workspaceSessions}
			nodes={nodes}
			selectedNodeID={selectedNodeID}
			selectedSessionID={selectedSessionID}
			unreadOf={(nodeID, sessionID, updatedAt) =>
				isUnread(updatedAt, watermarks[watermarkKey(nodeID, sessionID)], Date.now())
			}
			onSelectSession={(nodeID, sessionID) => {
				const next = markRead(watermarks, nodeID, sessionID);
				if (next !== watermarks) setWatermarks(next);
				// 换节点时先丢掉旧列表，避免新节点配上旧会话的目录。
				if (nodeID !== selectedNodeID) setSessions([]);
				setSelectedNodeID(nodeID);
				openSessionPane(sessionID);
			}}
			onNewTask={onNewTask}
			onOpenProject={onOpenProject}
			loading={workspaceLoading}
			error={workspaceError}
			stateOf={(nodeID, sessionID) => sessionStates[nodeID]?.[sessionID]}
			pendingOf={(nodeID, sessionID) => {
				const row = overview
					.find((node) => node.node_id === nodeID)
					?.sessions.find((session) => session.session_id === sessionID);
				return row ? row.pending_permissions + (row.pending_forms ?? 0) : 0;
			}}
			archivedOf={isArchived}
			markedArchivedOf={isMarkedArchived}
			onToggleArchived={(nodeID, sessionID) =>
				void setArchived(nodeID, sessionID, !isMarkedArchived(nodeID, sessionID))
			}
			onRefresh={refresh}
			embedded={embedded}
		/>
	);

	const panel = (
		<SessionPanel
			node={selectedNode}
			session={selectedSession}
			messages={messages}
			permissions={permissions}
			forms={forms}
			streamConnected={connected}
			loadingMessages={messagesLoading}
			interrupting={interrupting}
			onSend={send}
			onSendCommand={sendCommand}
			catalog={catalog}
			catalogLoading={catalogLoading}
			onInterrupt={interrupt}
			onSubmitForm={replyForm}
			onCancelForm={cancelForm}
			onResolvePermission={resolvePermission}
			onRefresh={refresh}
			hasOlder={Boolean(nextCursor)}
			loadingOlder={loadingOlder}
			onLoadOlder={loadOlder}
			offline={offline}
			onBack={isMobile ? closeSessionPane : undefined}
		/>
	);

	// 手机端单栏：列表与会话二选一，避免侧栏把会话区挤出屏幕。
	if (isMobile) {
		return (
			<div className="flex h-dvh flex-col overflow-hidden">
				{topError ? (
					<div className="border-b border-destructive/20 bg-destructive/5 px-3 py-1.5 text-[11px] text-destructive md:px-4 md:py-2 md:text-xs">
						{topError}
					</div>
				) : null}
				{mobilePane === "session" && selectedSession ? panel : renderSidebar(false)}
			</div>
		);
	}

	const portaledSidebar = sidebarSlot.element
		? createPortal(renderSidebar(true), sidebarSlot.element)
		: null;

	return (
		<div className="flex h-dvh overflow-hidden">
			{sidebarSlot.available ? portaledSidebar : renderSidebar(false)}
			<main className="flex min-w-0 flex-1 flex-col">
				{nodesLoading ? (
					<div className="flex h-14 items-center border-b px-4 text-sm text-muted-foreground">
						正在加载控制台…
					</div>
				) : null}
				{topError ? (
					<div className="border-b border-destructive/20 bg-destructive/5 px-3 py-1.5 text-[11px] text-destructive md:px-4 md:py-2 md:text-xs">
						{topError}
					</div>
				) : null}
				{panel}
			</main>
		</div>
	);
}
