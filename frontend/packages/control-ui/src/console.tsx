"use client";

import {
	applyTimingEvent,
	overlayTimings,
	type PromptSkill,
	type QueuedPrompt,
	type UsageSessionDetail,
} from "@lework/api";
import { useIsMobile } from "@lework/ui/hooks/use-mobile";
import { useEffect, useMemo, useRef, useState } from "react";
import { enqueueWithAttachments, sendWithAttachments } from "./attachments";
import { useCacheStatus } from "./cache/use-cache-status";
import { useCatalog } from "./catalog/use-catalog";
import { isCompletionEvent, playCompletionSound } from "./completion-sound";
import { SessionPanel } from "./components/session-panel";
import { ConsoleSessionSidebar } from "./console-app/console-sidebar";
import { useConsoleWorkspace } from "./console-app/workspace-provider";
import { useControlApi } from "./context";
import { hasSessionFork, sessionEngine } from "./engines";
import {
	hasTailOverlap,
	MESSAGE_PAGE_LIMIT,
	mergeTail,
	nextAfterTail,
	prependOlder,
} from "./message-history";
import { notifyCompletion, resetNotificationBadge } from "./notifications";
import type {
	ControlEvent,
	EventTiming,
	FormAnswerValue,
	Message,
	MessagePage,
	PendingForm,
	PermissionRequest,
} from "./types";
import { parseForm } from "./types";

function errorMessage(error: unknown, fallback: string): string {
	return error instanceof Error ? error.message : fallback;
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
}

/**
 * ControlConsole 是 OpenCode 控制台的完整会话界面。
 *
 * 控制面内嵌页与 PC 的会话深链共用它：节点、会话、消息、审批、Diff、文件、
 * 终端的行为只有这一份实现，宿主只通过 `ControlApiProvider` 提供客户端与
 * 传输地址。页面级差异（深链选中、侧栏跳转）通过 props 注入。
 */
export function ControlConsole({ initialNodeID, initialSessionID }: ControlConsoleProps = {}) {
	const { client, cache } = useControlApi();
	const offline = useCacheStatus(cache).offline;
	const workspace = useConsoleWorkspace();
	const selectedNodeID = workspace.selection?.nodeID ?? null;
	const selectedSessionID = workspace.selection?.sessionID ?? null;
	const selectedNode = workspace.selectedNode;
	const selectedSession = workspace.selectedSession;

	const [messages, setMessages] = useState<Message[]>([]);
	const [liveTimings, setLiveTimings] = useState<ReadonlyMap<string, EventTiming>>(() => new Map());
	const [messagesLoading, setMessagesLoading] = useState(false);
	const [messagesError, setMessagesError] = useState<string | null>(null);
	const [messagesRefresh, setMessagesRefresh] = useState({ seq: 0, reset: false });
	const [nextCursor, setNextCursor] = useState<string | null | undefined>(undefined);
	const [loadingOlder, setLoadingOlder] = useState(false);
	const messagesRef = useRef<Message[]>([]);
	messagesRef.current = messages;

	const requestMessages = (reset: boolean) => {
		setMessagesRefresh((value) => ({ seq: value.seq + 1, reset }));
	};
	const [permissions, setPermissions] = useState<PermissionRequest[]>([]);
	const [permissionsRefresh, setPermissionsRefresh] = useState(0);
	const [forms, setForms] = useState<PendingForm[]>([]);
	const [formsRefresh, setFormsRefresh] = useState(0);
	const [queuedPrompts, setQueuedPrompts] = useState<QueuedPrompt[]>([]);
	const [queueRefresh, setQueueRefresh] = useState(0);
	const [queueError, setQueueError] = useState<string | null>(null);
	const [interrupting, setInterrupting] = useState(false);
	const [usage, setUsage] = useState<UsageSessionDetail | null>(null);
	// 手机端单栏：先在节点/会话列表，选中会话后切到会话面板；桌面端忽略该状态。
	const [mobilePane, setMobilePane] = useState<"list" | "session">("list");
	const isMobile = useIsMobile();

	// URL 带会话时手机端直接进入会话面板；裸控制台仍从列表开始。
	useEffect(() => {
		if (initialSessionID) setMobilePane("session");
	}, [initialSessionID]);

	// URL 选中同步给 Provider；裸路径不清空已有选中。
	useEffect(() => {
		workspace.syncRouteSelection(initialNodeID, initialSessionID);
	}, [initialNodeID, initialSessionID, workspace.syncRouteSelection]);

	// 控制台没有显式选中时（含 URL 指向已删除会话），Provider 会挑最近一条兜底。
	useEffect(() => {
		workspace.ensureSelection();
	}, [
		workspace.ensureSelection,
		workspace.loading.sessions,
		workspace.selection,
		workspace.sessions.length,
	]);

	const { catalog, loading: catalogLoading } = useCatalog(
		client,
		selectedNodeID ?? "",
		selectedSession?.directory,
		selectedSession ? sessionEngine(selectedSession) === "opencode" : false,
	);

	const messagesTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

	// 事件没有重放：选中会话先用快照补齐，再把事件新增的卡片并入。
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

	// 事件没有重放：选中会话先拉一次服务端队列快照，之后按 queue.updated 刷新。
	useEffect(() => {
		if (!selectedNodeID || !selectedSessionID) {
			setQueuedPrompts([]);
			return;
		}
		let cancelled = false;
		client
			.listSessionQueue(selectedNodeID, selectedSessionID)
			.then((snapshot) => {
				if (!cancelled) setQueuedPrompts(snapshot);
			})
			.catch(() => {
				// 老控制面没有队列端点时按空队列降级，不阻塞会话。
			});
		return () => {
			cancelled = true;
		};
	}, [client, selectedNodeID, selectedSessionID, queueRefresh]);

	// 切换会话时清空旧消息与旧审批；审批必须跟着它原来的节点/会话走。
	useEffect(() => {
		setMessages([]);
		setLiveTimings(new Map());
		setPermissions([]);
		setForms([]);
		setQueuedPrompts([]);
		setQueueError(null);
		setNextCursor(undefined);
		setLoadingOlder(false);
		setUsage(null);
	}, [selectedNodeID, selectedSessionID]);

	// 会话级用量是派生读数：采集器可能比消息晚几秒写入，因此消息刷新后
	// 再补拉一次；没有同步行（新会话/未采集）时静默隐藏，不冒充 0。
	useEffect(() => {
		if (!selectedNodeID || !selectedSessionID) {
			setUsage(null);
			return;
		}
		let cancelled = false;
		const load = () => {
			client
				.getUsageSession(selectedNodeID, selectedSessionID)
				.then((body) => {
					if (!cancelled) setUsage(body);
				})
				.catch(() => {
					if (!cancelled) setUsage(null);
				});
		};
		load();
		const timer = setTimeout(load, 4000);
		return () => {
			cancelled = true;
			clearTimeout(timer);
		};
	}, [client, selectedNodeID, selectedSessionID, messagesRefresh]);

	// The token is an intentional trigger; the effect body reads the latest IDs.
	useEffect(() => {
		if (!selectedNodeID || !selectedSessionID) {
			setMessages([]);
			setNextCursor(undefined);
			return;
		}
		let cancelled = false;
		const node = selectedNodeID;
		const session = selectedSessionID;
		const reset = messagesRefresh.reset;
		setMessagesLoading(true);
		setMessagesError(null);
		const hydrate = async () => {
			const cached = await cache?.readMessages?.(node, session).catch(() => null);
			if (cancelled || !cached || messagesRef.current.length > 0) return;
			messagesRef.current = cached.messages;
			setMessages(cached.messages);
			setNextCursor((current) => (current === undefined ? cached.next : current));
		};
		const replaceCache = async (page: MessagePage) => {
			try {
				await cache?.replaceMessages?.(node, session, page);
			} catch {
				// 缓存写失败不影响在线结果。
			}
		};
		void hydrate()
			.then(() => client.listMessages(node, session, undefined, MESSAGE_PAGE_LIMIT))
			.then(async (page) => {
				if (cancelled) return;
				if (reset) {
					setMessages(page.messages);
					setNextCursor(page.next ?? null);
					await replaceCache(page);
				} else if (!hasTailOverlap(messagesRef.current, page.messages)) {
					setMessages(page.messages);
					setNextCursor(page.next ?? null);
					await replaceCache(page);
				} else {
					setMessages((current) => mergeTail(current, page.messages));
					setNextCursor((current) => nextAfterTail(current, page.next));
				}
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
	}, [cache, client, selectedNodeID, selectedSessionID, messagesRefresh]);

	const loadOlder = async () => {
		if (
			!selectedNodeID ||
			!selectedSessionID ||
			typeof nextCursor !== "string" ||
			!nextCursor ||
			loadingOlder
		)
			return;
		setLoadingOlder(true);
		setMessagesError(null);
		try {
			const page = await client.listMessages(
				selectedNodeID,
				selectedSessionID,
				nextCursor,
				MESSAGE_PAGE_LIMIT,
			);
			setMessages((current) => prependOlder(current, page.messages));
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
		};
	}, []);

	const handleEvent = (event: ControlEvent) => {
		if (isCompletionEvent(event.type)) {
			// 子会话完成不响：主会话这一轮可能还在跑，提前提醒会误导（与移动端一致）。
			const childSession = workspace.overview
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
		const timing = event.timing;
		if (timing && event.session_id === selectedSessionID) {
			setLiveTimings((current) => applyTimingEvent(current, timing));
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
		// 任意节点的会话增改由 Provider 负责刷新侧栏列表；面板只关心当前会话。
		if (!selectedSessionID || event.session_id !== selectedSessionID) return;

		if (event.type === "session.queue.updated") {
			setQueueRefresh((value) => value + 1);
			return;
		}

		if (messagesTimer.current) clearTimeout(messagesTimer.current);
		messagesTimer.current = setTimeout(() => requestMessages(false), 250);
	};

	const handleEventRef = useRef(handleEvent);
	handleEventRef.current = handleEvent;

	const resyncPanel = () => {
		setLiveTimings(new Map());
		requestMessages(true);
		setPermissionsRefresh((value) => value + 1);
		setFormsRefresh((value) => value + 1);
		setQueueRefresh((value) => value + 1);
	};

	useEffect(() => {
		return workspace.events.subscribe((event) => handleEventRef.current(event));
	}, [workspace.events.subscribe]);

	useEffect(() => {
		if (workspace.events.resyncTick === 0) return;
		resyncPanel();
	}, [workspace.events.resyncTick]);

	const connected = workspace.events.connected;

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
		if (connected && !wasConnected.current) resyncPanel();
		if (!connected) setLiveTimings(new Map());
		wasConnected.current = connected;
	}, [connected]);

	// SSE 不可用时（反代缓冲、断线重连）用轮询兜底，保证对话仍能推进。
	useEffect(() => {
		if (connected) return;
		const timer = setInterval(() => {
			if (selectedSessionID) requestMessages(false);
		}, 5_000);
		return () => clearInterval(timer);
	}, [connected, selectedSessionID]);

	// 手机端会话页是 pushState 出来的虚拟层级，系统返回键应回到列表而不是退出。
	useEffect(() => {
		if (!isMobile) return;
		const onPopState = () => setMobilePane("list");
		window.addEventListener("popstate", onPopState);
		return () => window.removeEventListener("popstate", onPopState);
	}, [isMobile]);

	const selectForMobile = (nodeID: string, sessionID: string) => {
		workspace.selectSession(nodeID, sessionID);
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

	// 分叉后跳到新会话；会话列表由 session.forked 事件重拉，这里先切选中，
	// 列表补齐前面板短暂为空是正常过渡。
	const forkSession = async (before?: string) => {
		if (!selectedNodeID || !selectedSessionID) throw new Error("没有选择会话");
		try {
			const created = await client.forkSession(selectedNodeID, selectedSessionID, before);
			workspace.refresh();
			if (isMobile) selectForMobile(selectedNodeID, created.id);
			else workspace.selectSession(selectedNodeID, created.id);
		} catch (error) {
			setMessagesError(errorMessage(error, "分叉失败"));
		}
	};

	const send = async (text: string, files: File[], skills?: PromptSkill[]) => {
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
			undefined,
			skills,
		);
		if (workspace.markedArchivedOf(selectedNodeID, selectedSessionID)) {
			workspace.toggleArchived(selectedNodeID, selectedSessionID);
		}
		requestMessages(false);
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
		if (workspace.markedArchivedOf(selectedNodeID, selectedSessionID)) {
			workspace.toggleArchived(selectedNodeID, selectedSessionID);
		}
		requestMessages(false);
	};

	const interrupt = async () => {
		if (!selectedNodeID || !selectedSessionID) return;
		setInterrupting(true);
		try {
			await client.interruptSession(selectedNodeID, selectedSessionID);
			requestMessages(false);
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
		requestMessages(false);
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
		requestMessages(false);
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
		requestMessages(false);
	};

	const queueSend = async (
		body: string,
		files: File[],
		skills?: PromptSkill[],
		commandName?: string,
	) => {
		if (!selectedNodeID || !selectedSessionID) throw new Error("没有选择会话");
		const directory = selectedSession?.directory;
		if (!directory) throw new Error("会话没有工作目录");
		setQueueError(null);
		await enqueueWithAttachments(
			client,
			selectedNodeID,
			selectedSessionID,
			directory,
			body,
			files,
			commandName,
			skills,
		);
		if (workspace.markedArchivedOf(selectedNodeID, selectedSessionID)) {
			workspace.toggleArchived(selectedNodeID, selectedSessionID);
		}
		setQueueRefresh((value) => value + 1);
	};

	const cancelQueuedItem = async (id: string) => {
		if (!selectedNodeID || !selectedSessionID) return;
		setQueueError(null);
		try {
			await client.cancelQueuedPrompt(selectedNodeID, selectedSessionID, id);
		} catch (caught) {
			setQueueError(errorMessage(caught, "无法取消排队消息"));
		} finally {
			setQueueRefresh((value) => value + 1);
		}
	};

	const sendQueuedItem = async (id: string) => {
		if (!selectedNodeID || !selectedSessionID) return;
		setQueueError(null);
		try {
			await client.sendQueuedPromptNow(selectedNodeID, selectedSessionID, id);
			requestMessages(false);
		} catch (caught) {
			setQueueError(errorMessage(caught, "无法发送排队消息"));
		} finally {
			setQueueRefresh((value) => value + 1);
		}
	};

	const refresh = () => {
		workspace.refresh();
		requestMessages(true);
		setPermissionsRefresh((value) => value + 1);
		setFormsRefresh((value) => value + 1);
		setQueueRefresh((value) => value + 1);
	};

	const selectedState =
		selectedNodeID && selectedSessionID
			? workspace.stateOf(selectedNodeID, selectedSessionID)
			: undefined;
	const sessionBusy = selectedState
		? selectedState === "running" || selectedState === "waiting_permission"
		: Boolean(selectedSession?.running);

	const displayMessages = useMemo(
		() => overlayTimings(messages, liveTimings),
		[messages, liveTimings],
	);

	const panel = (
		<SessionPanel
			node={selectedNode}
			session={selectedSession}
			messages={displayMessages}
			permissions={permissions}
			forms={forms}
			streamConnected={connected}
			loadingMessages={messagesLoading}
			interrupting={interrupting}
			onSend={send}
			onSendCommand={sendCommand}
			onQueueSend={queueSend}
			queuedPrompts={queuedPrompts}
			queueError={queueError}
			onCancelQueued={cancelQueuedItem}
			onSendQueuedNow={sendQueuedItem}
			running={sessionBusy}
			catalog={catalog}
			catalogLoading={catalogLoading}
			onInterrupt={interrupt}
			onSubmitForm={replyForm}
			onCancelForm={cancelForm}
			onResolvePermission={resolvePermission}
			onRefresh={refresh}
			hasOlder={typeof nextCursor === "string" && nextCursor.length > 0}
			loadingOlder={loadingOlder}
			onLoadOlder={loadOlder}
			onFork={
				selectedSession &&
				sessionEngine(selectedSession) === "opencode" &&
				hasSessionFork(selectedNode)
					? forkSession
					: undefined
			}
			offline={offline}
			archived={Boolean(
				selectedNodeID &&
					selectedSessionID &&
					workspace.markedArchivedOf(selectedNodeID, selectedSessionID),
			)}
			onToggleArchived={
				selectedNodeID && selectedSessionID
					? () => workspace.toggleArchived(selectedNodeID, selectedSessionID)
					: undefined
			}
			usage={usage}
			onBack={isMobile ? closeSessionPane : undefined}
		/>
	);

	const topError =
		workspace.errors.nodes ||
		workspace.errors.projects ||
		workspace.errors.sessions ||
		messagesError;

	// 手机端单栏：列表与会话二选一，避免侧栏把会话区挤出屏幕。
	if (isMobile) {
		return (
			<div className="flex h-dvh flex-col overflow-hidden">
				{topError ? (
					<div className="border-b border-destructive/20 bg-destructive/5 px-3 py-1.5 text-[11px] text-destructive md:px-4 md:py-2 md:text-xs">
						{topError}
					</div>
				) : null}
				{mobilePane === "session" && selectedSession ? (
					panel
				) : (
					<ConsoleSessionSidebar embedded={false} onSelectSession={selectForMobile} />
				)}
			</div>
		);
	}

	return (
		<div className="flex h-dvh overflow-hidden">
			<main className="flex min-w-0 flex-1 flex-col">
				{workspace.loading.nodes ? (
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
