import type {
	FormAnswerValue,
	Message,
	MessagePage,
	PendingForm,
	PendingPermission,
	PromptSkill,
	QueuedPrompt,
	QueuePromptInput,
	SessionState,
} from "@lework/api";
import { ApiError, mergeForm } from "@lework/api";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { createClient } from "../api/client";
import {
	applyLiveEvent,
	clearBuffer,
	createLiveBuffer,
	type LiveBuffer,
	mergeSnapshot,
} from "../events/live-buffer";
import { isResyncEvent, stateAfterPendingCleared } from "../events/merge";
import { needsRefetch } from "../events/structural";
import { useControlEvents } from "../events/use-control-events";
import type { Settings } from "../settings/settings";
import {
	hasTailOverlap,
	MESSAGE_PAGE_LIMIT,
	mergeTail,
	nextAfterTail,
	prependOlder,
	sessionHistoryCache,
} from "./history";
import { messageText } from "./messages";
import { mergePermission } from "./permissions";

type Decision = "once" | "always" | "reject";

/** REFETCH_DEBOUNCE_MS 把结构性事件合并成一次快照请求。 */
const REFETCH_DEBOUNCE_MS = 500;

function idempotencyKey(nodeID: string, sessionID: string): string {
	return `${nodeID}:${sessionID}:${Date.now()}:${Math.random().toString(36).slice(2)}`;
}

/** isSessionMissing 识别「会话不存在」，兼容 404 与包装后的 agent_error。 */
function isSessionMissing(caught: unknown): boolean {
	if (!(caught instanceof ApiError)) return false;
	if (caught.status === 404) return true;
	return caught.status === 502 && /not\s*found|notfound/i.test(caught.message);
}

// ignoreRefreshError 用于后台增量与对账：失败时保留旧数据，
// 下一次事件、重连或手动刷新会纠正，不必打扰用户。
function ignoreRefreshError(): void {
	// 故意留空。
}

/** contentSignature 只关心「可见文本是否变长」，用来判断跟随期间有没有新内容。 */
function contentSignature(messages: Message[]): string {
	let total = 0;
	for (const message of messages) total += messageText(message).length;
	return `${messages.length}:${total}`;
}

// useSession 维护一个会话的只读视图与审批列表。
//
// 打开页面先向服务端要快照（消息 + 待审批），事件只做增量；回复永远以
// permission ID 提交，绝不把本地卡片当作审批状态。
//
// 流式文本单独存 live 缓冲：快照只允许延伸、不允许缩短（见 live-buffer），
// 所以 delta 与快照交错时不会出现重复或回缩的文本。执行状态由事件维护，
// 页面若在 overview 里命中则以 overview 为准（它是服务端投影）。
export function useSession(
	settings: Settings | null,
	nodeID: string,
	sessionID: string,
): {
	messages: Message[];
	permissions: PendingPermission[];
	forms: PendingForm[];
	loading: boolean;
	error: string | null;
	refresh: () => void;
	reply: (permissionID: string, decision: Decision, message?: string) => Promise<void>;
	replyForm: (formID: string, answer: Record<string, FormAnswerValue>) => Promise<void>;
	cancelForm: (formID: string, message?: string) => Promise<void>;
	send: (text: string, commandName?: string, skills?: PromptSkill[]) => Promise<void>;
	/** queue 是服务端尚未结束的排队消息；老控制面没有该端点时保持为空。 */
	queue: QueuedPrompt[];
	enqueue: (input: QueuePromptInput) => Promise<QueuedPrompt>;
	cancelQueued: (id: string) => Promise<void>;
	sendQueuedNow: (id: string) => Promise<void>;
	interrupt: () => Promise<void>;
	connected: boolean;
	/** sending 表示 prompt 正在提交，避免重复点击。 */
	sending: boolean;
	/** notFound 表示会话已不存在（深链过期或消息被删）。 */
	notFound: boolean;
	/** state 是页面本地从事件派生的执行状态；overview 命中时由页面覆盖。 */
	state: SessionState | null;
	/** hasNewBelow 表示跟随已暂停（用户向上翻历史）期间又来了新内容。 */
	hasNewBelow: boolean;
	/** following 表示页面当前是否跟随底部；滚动逻辑据此决定是否自动贴底。 */
	following: boolean;
	/** setFollowing 由页面在滚动时同步：贴底 true，翻历史 false。 */
	setFollowing: (following: boolean) => void;
	/** jumpToLatest 恢复跟随并清掉「有新内容」。 */
	jumpToLatest: () => void;
	/** hasOlder 表示还有更早一页可加载。 */
	hasOlder: boolean;
	loadingOlder: boolean;
	loadOlder: () => Promise<void>;
} {
	const client = useMemo(
		() => (settings && sessionID ? createClient(settings) : null),
		[settings, sessionID],
	);
	const cacheKey = `${settings?.baseUrl ?? ""}|${settings?.email ?? ""}|${nodeID}:${sessionID}`;
	const [snapshot, setSnapshotState] = useState<Message[]>([]);
	// 异步响应与事件回调读不到最新渲染值，用 ref 镜像当前快照与游标。
	const snapshotRef = useRef<Message[]>([]);
	const activeKeyRef = useRef(cacheKey);
	activeKeyRef.current = cacheKey;
	const updateSnapshot = useCallback((next: Message[]) => {
		snapshotRef.current = next;
		setSnapshotState(next);
	}, []);
	const [nextCursor, setNextCursorState] = useState<string | null | undefined>(undefined);
	const nextCursorRef = useRef<string | null | undefined>(undefined);
	const setNextCursor = useCallback((next: string | null | undefined) => {
		nextCursorRef.current = next;
		setNextCursorState(next);
	}, []);
	const [loadingOlder, setLoadingOlder] = useState(false);
	const loadingOlderRef = useRef(false);
	const [buffer, setBuffer] = useState<LiveBuffer>(createLiveBuffer);
	const [permissions, setPermissionsState] = useState<PendingPermission[]>([]);
	const [forms, setFormsState] = useState<PendingForm[]>([]);
	const [queue, setQueue] = useState<QueuedPrompt[]>([]);
	// 事件回调读不到最新的 React 状态，用 ref 保留一份同步镜像：
	// 判断「是否还有待审批」依赖它，旧值会让状态点在回复后卡住。
	const permissionsRef = useRef<PendingPermission[]>([]);
	const setPermissions = useCallback((next: PendingPermission[]) => {
		permissionsRef.current = next;
		setPermissionsState(next);
	}, []);
	// 与 permissions 对称：事件回调读不到最新渲染值，需要同步镜像。
	const formsRef = useRef<PendingForm[]>([]);
	const setForms = useCallback((next: PendingForm[]) => {
		formsRef.current = next;
		setFormsState(next);
	}, []);
	// syncPendingState 在审批/表单数量变化后同步状态点：仍有待处理就等待，
	// 否则只有等待态回到 running；迟到事件不能把已结束的会话复活。
	const syncPendingState = useCallback((pending: number) => {
		setState((previous) =>
			pending > 0 ? "waiting_permission" : stateAfterPendingCleared(previous),
		);
	}, []);
	const [loading, setLoading] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const [sending, setSending] = useState(false);
	const [notFound, setNotFound] = useState(false);
	const [state, setState] = useState<SessionState | null>(null);
	const [following, setFollowingState] = useState(true);
	const [hasNewBelow, setHasNewBelow] = useState(false);

	// 快照与缓冲分开存，messages 是两者的投影；渲染期间不修改缓冲。
	const messages = useMemo(() => mergeSnapshot(snapshot, buffer).messages, [snapshot, buffer]);

	const applyPage = useCallback(
		(page: MessagePage, mode: "tail" | "reset") => {
			const reset = mode === "reset" || !hasTailOverlap(snapshotRef.current, page.messages);
			if (reset) {
				const next = page.next ?? null;
				updateSnapshot(page.messages);
				setNextCursor(next);
				// 快照已经覆盖到的缓冲条目就地丢弃，避免同一段文本被两条路径重复维护。
				setBuffer((current) => mergeSnapshot(page.messages, current).buffer);
				sessionHistoryCache.set(cacheKey, { messages: page.messages, next });
				return;
			}
			const merged = mergeTail(snapshotRef.current, page.messages);
			const next = nextAfterTail(nextCursorRef.current, page.next);
			updateSnapshot(merged);
			setNextCursor(next);
			setBuffer((current) => mergeSnapshot(merged, current).buffer);
			sessionHistoryCache.set(cacheKey, { messages: merged, next });
		},
		[cacheKey, setNextCursor, updateSnapshot],
	);

	const loadMessages = useCallback(
		async (mode: "tail" | "reset" = "tail") => {
			if (!client || !sessionID) return;
			const page = await client.listMessages(nodeID, sessionID, undefined, MESSAGE_PAGE_LIMIT);
			// 会话已切换时丢弃旧请求，避免旧快照覆盖新会话。
			if (activeKeyRef.current !== cacheKey) return;
			applyPage(page, mode);
		},
		[applyPage, cacheKey, client, nodeID, sessionID],
	);

	const loadOlder = useCallback(async () => {
		if (!client || !sessionID || loadingOlderRef.current) return;
		const cursor = nextCursorRef.current;
		if (typeof cursor !== "string" || cursor.length === 0) return;
		loadingOlderRef.current = true;
		setLoadingOlder(true);
		try {
			const page = await client.listMessages(nodeID, sessionID, cursor, MESSAGE_PAGE_LIMIT);
			if (activeKeyRef.current !== cacheKey) return;
			const merged = prependOlder(snapshotRef.current, page.messages);
			const next = page.next ?? null;
			updateSnapshot(merged);
			setNextCursor(next);
			sessionHistoryCache.set(cacheKey, { messages: merged, next });
		} catch {
			// 加载旧历史失败时保留当前消息，用户可再次点击重试。
		} finally {
			loadingOlderRef.current = false;
			setLoadingOlder(false);
		}
	}, [cacheKey, client, nodeID, sessionID, setNextCursor, updateSnapshot]);

	const loadPermissions = useCallback(async () => {
		if (!client || !sessionID) return;
		setPermissions(await client.listPendingPermissions(nodeID, sessionID));
	}, [client, nodeID, sessionID, setPermissions]);

	// 表单接口在旧控制面/旧节点上不存在；失败只是降级成“没有表单”，
	// 不能把整个会话页变成错误页。
	const loadForms = useCallback(async () => {
		if (!client || !sessionID) return;
		try {
			setForms(await client.listPendingForms(nodeID, sessionID));
		} catch {
			// 保留当前值，下一次事件或刷新会纠正。
		}
	}, [client, nodeID, sessionID, setForms]);

	const loadQueue = useCallback(async () => {
		if (!client || !sessionID) return;
		try {
			setQueue(await client.listSessionQueue(nodeID, sessionID));
		} catch {
			// 老控制面没有队列端点：降级成没有排队消息，不阻塞会话页。
		}
	}, [client, nodeID, sessionID]);

	const refresh = useCallback(() => {
		if (!client) return;
		setLoading(true);
		setError(null);
		setNotFound(false);
		void Promise.all([loadMessages("reset"), loadPermissions(), loadForms(), loadQueue()])
			.catch((caught: unknown) => {
				// 会话被删除或深链过期时，整页没有可展示内容；单独标记出来，
				// 让页面给出「去待审批/回我的」出口而不是空消息流。
				// 控制面把 OpenCode 的 404 包成 502 agent_error，消息里带
				// "not found"，所以两个形状都要认。
				if (isSessionMissing(caught)) {
					sessionHistoryCache.delete(cacheKey);
					setNotFound(true);
					return;
				}
				setError(caught instanceof Error ? caught.message : "failed to load session");
			})
			.finally(() => setLoading(false));
	}, [cacheKey, client, loadMessages, loadPermissions, loadForms, loadQueue]);

	// 进入或切换会话：先用运行期缓存垫上，再拉最新页做尾合并。
	const initialize = useCallback(() => {
		setLoadingOlder(false);
		loadingOlderRef.current = false;
		setBuffer(clearBuffer());
		setState(null);
		setPermissions([]);
		setForms([]);
		setQueue([]);
		if (!client || !sessionID) {
			updateSnapshot([]);
			setNextCursor(undefined);
			return;
		}
		const cached = sessionHistoryCache.get(cacheKey);
		updateSnapshot(cached?.messages ?? []);
		setNextCursor(cached ? cached.next : undefined);
		setLoading(true);
		setError(null);
		setNotFound(false);
		void Promise.all([loadMessages("tail"), loadPermissions(), loadForms(), loadQueue()])
			.catch((caught: unknown) => {
				if (isSessionMissing(caught)) {
					sessionHistoryCache.delete(cacheKey);
					setNotFound(true);
					return;
				}
				setError(caught instanceof Error ? caught.message : "failed to load session");
			})
			.finally(() => setLoading(false));
	}, [
		cacheKey,
		client,
		loadForms,
		loadMessages,
		loadPermissions,
		loadQueue,
		sessionID,
		setForms,
		setNextCursor,
		setPermissions,
		updateSnapshot,
	]);

	useEffect(() => {
		initialize();
	}, [initialize]);

	const debounce = useRef<ReturnType<typeof setTimeout> | null>(null);
	useEffect(() => {
		return () => {
			if (debounce.current) clearTimeout(debounce.current);
		};
	}, []);

	const { connected } = useControlEvents(
		sessionID ? settings : null,
		(event) => {
			// 节点重连后事件可能断档：清掉本地增量与派生状态，整页重拉一次。
			if (isResyncEvent(event, nodeID)) {
				setBuffer(clearBuffer());
				setState(null);
				setPermissions([]);
				setForms([]);
				setQueue([]);
				refresh();
				return;
			}
			// session 过滤会保留节点级事件（如 resync），其余会话的事件仍在上面拦掉。
			if (event.node_id !== nodeID || event.session_id !== sessionID) return;
			if (event.type === "session.queue.updated") {
				void loadQueue();
				return;
			}

			const permissionEvent =
				event.type === "permission.asked" ||
				event.type === "permission.replied" ||
				event.type === "permission.resolved";
			if (event.type.startsWith("form.")) {
				const next = mergeForm(formsRef.current, event);
				setForms(next);
				syncPendingState(next.length + permissionsRef.current.length);
			}

			if (permissionEvent) {
				const next = mergePermission(permissionsRef.current, event);
				setPermissions(next);
				// 审批与表单任一仍待处理，状态点就必须继续显示等待。
				syncPendingState(next.length + formsRef.current.length);
			}

			switch (event.type) {
				case "session.execution.started":
					setState("running");
					break;
				case "session.execution.succeeded":
				case "session.execution.interrupted":
					// 执行结束意味着本轮不可能再有待审批或表单，服务端也会清空。
					setPermissions([]);
					setForms([]);
					setState("idle");
					break;
				case "session.execution.failed":
					setPermissions([]);
					setForms([]);
					setState("error");
					break;
				default:
					break;
			}

			// 增量只进本地缓冲（只在 live=1 时才会到达），不触发整页重拉。
			if (event.type === "session.text.delta" || event.type === "session.text.ended") {
				setBuffer((previous) => applyLiveEvent(previous, event));
			}
			if (!needsRefetch(event.type)) return;

			// 消息流更新频繁，合并成一次拉取，避免每个结构事件都打服务端。
			if (debounce.current) clearTimeout(debounce.current);
			debounce.current = setTimeout(() => {
				void loadMessages().catch(ignoreRefreshError);
			}, REFETCH_DEBOUNCE_MS);
		},
		() => {
			// 断线重连：本地增量与派生状态都可能落后，清空后从快照重建。
			setBuffer(clearBuffer());
			setState(null);
			setForms([]);
			void loadMessages("reset").catch(ignoreRefreshError);
			void loadPermissions().catch(ignoreRefreshError);
			void loadForms();
			void loadQueue();
		},
		// live=1 才收增量事件；session 过滤把这条流收窄到当前会话（节点级事件保留）。
		// 子代理页在还没找到子会话时 sessionID 为空，此时不能订阅整节点的
		// live 流：高频增量会白白消耗流量，也没有可归属的会话。
		{ filter: { nodeID, sessionID, live: true } },
	);

	// 跟随暂停期间内容变长时亮「有新内容」；恢复跟随后签名重新对齐。
	const signature = useMemo(() => contentSignature(messages), [messages]);
	const followedSignature = useRef(signature);
	useEffect(() => {
		if (following) {
			followedSignature.current = signature;
			setHasNewBelow(false);
			return;
		}
		if (signature !== followedSignature.current) setHasNewBelow(true);
	}, [signature, following]);

	const setFollowing = useCallback((next: boolean) => {
		setFollowingState(next);
	}, []);

	const jumpToLatest = useCallback(() => {
		setFollowingState(true);
		setHasNewBelow(false);
	}, []);

	const reply = useCallback(
		async (permissionID: string, decision: Decision, message?: string) => {
			if (!client) throw new Error("not connected");
			await client.replyPermission(nodeID, sessionID, permissionID, decision, message);
			setPermissions(permissionsRef.current.filter((item) => item.id !== permissionID));
		},
		[client, nodeID, sessionID, setPermissions],
	);

	const replyForm = useCallback(
		async (formID: string, answer: Record<string, FormAnswerValue>) => {
			if (!client) throw new Error("not connected");
			try {
				await client.replyForm(nodeID, sessionID, formID, answer);
			} catch (caught) {
				// 失败后重拉，避免本地卡片与 OpenCode 的真实状态分叉。
				await loadForms();
				throw caught;
			}
			const next = formsRef.current.filter((form) => form.id !== formID);
			setForms(next);
			syncPendingState(next.length + permissionsRef.current.length);
		},
		[client, nodeID, sessionID, loadForms, setForms, syncPendingState],
	);

	const cancelForm = useCallback(
		async (formID: string, message?: string) => {
			if (!client) throw new Error("not connected");
			try {
				await client.cancelForm(nodeID, sessionID, formID, message);
			} catch (caught) {
				await loadForms();
				throw caught;
			}
			const next = formsRef.current.filter((form) => form.id !== formID);
			setForms(next);
			syncPendingState(next.length + permissionsRef.current.length);
		},
		[client, nodeID, sessionID, loadForms, setForms, syncPendingState],
	);

	const send = useCallback(
		async (text: string, commandName?: string, skills?: PromptSkill[]) => {
			if (!client) throw new Error("not connected");
			const trimmed = text.trim();
			if (!trimmed && !commandName) return;
			setSending(true);
			try {
				if (commandName) {
					await client.sendCommand(nodeID, sessionID, commandName, trimmed);
				} else {
					await client.sendPrompt(
						nodeID,
						sessionID,
						trimmed,
						idempotencyKey(nodeID, sessionID),
						...(skills?.length ? [skills] : []),
					);
				}
				await loadMessages();
			} finally {
				setSending(false);
			}
		},
		[client, nodeID, sessionID, loadMessages],
	);

	const enqueue = useCallback(
		async (input: QueuePromptInput) => {
			if (!client) throw new Error("not connected");
			const created = await client.enqueueSessionPrompt(nodeID, sessionID, input);
			await loadQueue();
			return created;
		},
		[client, nodeID, sessionID, loadQueue],
	);

	const cancelQueued = useCallback(
		async (id: string) => {
			if (!client) throw new Error("not connected");
			await client.cancelQueuedPrompt(nodeID, sessionID, id);
			await loadQueue();
		},
		[client, nodeID, sessionID, loadQueue],
	);

	const sendQueuedNow = useCallback(
		async (id: string) => {
			if (!client) throw new Error("not connected");
			await client.sendQueuedPromptNow(nodeID, sessionID, id);
			await Promise.all([loadQueue(), loadMessages()]);
		},
		[client, nodeID, sessionID, loadQueue, loadMessages],
	);

	const interrupt = useCallback(async () => {
		if (!client) throw new Error("not connected");
		await client.interruptSession(nodeID, sessionID);
		await loadMessages();
	}, [client, nodeID, sessionID, loadMessages]);

	return {
		messages,
		permissions,
		forms,
		loading,
		error,
		refresh,
		reply,
		replyForm,
		cancelForm,
		send,
		queue,
		enqueue,
		cancelQueued,
		sendQueuedNow,
		interrupt,
		connected,
		sending,
		notFound,
		state,
		hasNewBelow,
		following,
		setFollowing,
		jumpToLatest,
		hasOlder: typeof nextCursor === "string" && nextCursor.length > 0,
		loadingOlder,
		loadOlder,
	};
}
