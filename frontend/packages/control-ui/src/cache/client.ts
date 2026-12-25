import {
	type ApiClient,
	ApiError,
	type Message,
	type MessagePage,
	type NodeProject,
	type NodeView,
	type OverviewNode,
	type PendingForm,
	type PermissionRequest,
	type ProjectSummary,
	type Session,
} from "@lework/api";
import { mergeTail, prependOlder } from "../message-history";
import { type CacheKeys, cacheKeys } from "./keys";
import type { KvStore } from "./kv";
import { type PrefetchPort, runPrefetch } from "./prefetch";

/** CacheStatus 是离线横幅与门禁读取的缓存状态。 */
export type CacheStatus = { offline: boolean; lastSyncedAt: number | null };

/** CacheSource 是缓存客户端额外暴露给 UI 的只读能力。 */
export interface CacheSource {
	getStatus(): CacheStatus;
	subscribe(listener: (status: CacheStatus) => void): () => void;
	/** 只有登录过（authenticatedAt）且存在数据时才算可用缓存。 */
	hasCache(): Promise<boolean>;
	clear(): Promise<void>;
	markOffline(): void;
	/** 启动清理：lastSyncedAt 超过 maxAgeMs 就整库清空。 */
	pruneStale(maxAgeMs?: number): Promise<void>;
	/** 后台预取所有会话的首页消息。 */
	prefetch(): Promise<void>;
	readMessages(node: string, session: string): Promise<MessagePage | null>;
	replaceMessages(node: string, session: string, page: MessagePage): Promise<void>;
}

/** CachedApiClient 在 ApiClient 之上附带缓存状态。 */
export type CachedApiClient = ApiClient & { cache: CacheSource };

type Meta = {
	lastSyncedAt: number | null;
	authenticatedAt: number | null;
	accountID: string | null;
	prefetchedAt: number | null;
};

const EMPTY_META: Meta = {
	lastSyncedAt: null,
	authenticatedAt: null,
	accountID: null,
	prefetchedAt: null,
};
const MESSAGE_CACHE_LIMIT = 500;
const DEFAULT_MAX_AGE_MS = 30 * 24 * 60 * 60 * 1000;

// 离线时必须拒绝的写接口：这些操作会让远端产生状态，回放会冲突。
const BLOCKED_WRITES = [
	"renameNode",
	"setNodeColor",
	"deleteNode",
	"createSession",
	"renameSession",
	"deleteSession",
	"sendPrompt",
	"sendCommand",
	"enqueueSessionPrompt",
	"cancelQueuedPrompt",
	"sendQueuedPromptNow",
	"interruptSession",
	"replyPermission",
	"replyForm",
	"cancelForm",
	"replyNodeForm",
	"cancelNodeForm",
	"createProject",
	"setProjectPrimaryNode",
	"setProjectArchived",
	"createSchedule",
	"updateSchedule",
	"deleteSchedule",
	"runSchedule",
	"setPreference",
	"uploadFile",
	"createPTY",
	"closePTY",
	"claimConfirm",
	"createClaim",
	"startEngine",
	"restartEngine",
	"stopEngine",
	"startOpenCode",
	"restartOpenCode",
	"stopOpenCode",
] as const;

async function ignore<T>(run: () => Promise<T>): Promise<T | null> {
	try {
		return await run();
	} catch {
		return null;
	}
}

type CachedMessagePage = {
	messages: Message[];
	// undefined 表示游标未知，null 表示已翻到最早。
	next?: string | null;
};

/**
 * createCachedApiClient 给 ApiClient 套一层离线缓存。
 *
 * 只有「没有拿到响应」的失败才回退缓存；HTTP 错误（4xx/5xx）说明服务端
 * 有明确答复，拿旧数据顶上会掩盖真实故障。写接口离线时直接拒绝，不做队列。
 */
export function createCachedApiClient(
	base: ApiClient,
	store: KvStore,
	namespace: () => Promise<string>,
): CachedApiClient {
	let status: CacheStatus = { offline: false, lastSyncedAt: null };
	const listeners = new Set<(status: CacheStatus) => void>();

	const publish = (next: CacheStatus) => {
		if (next.offline === status.offline && next.lastSyncedAt === status.lastSyncedAt) return;
		status = next;
		for (const listener of listeners) listener(status);
	};

	let meta: Meta | null = null;
	let prefetching = false;
	let keysPromise: Promise<CacheKeys> | null = null;
	const keys = (): Promise<CacheKeys> => {
		keysPromise ??= namespace().then(cacheKeys);
		return keysPromise;
	};

	const loadMeta = async (): Promise<Meta> => {
		meta ??= (await ignore(async () => store.get<Meta>((await keys()).meta()))) ?? EMPTY_META;
		return meta;
	};

	const saveMeta = async (patch: Partial<Meta>): Promise<void> => {
		meta = { ...(await loadMeta()), ...patch };
		publish({ offline: status.offline, lastSyncedAt: meta.lastSyncedAt });
		await ignore(async () => store.set((await keys()).meta(), meta));
	};

	const touch = (): Promise<void> => saveMeta({ lastSyncedAt: Date.now() });
	const markOffline = () => {
		publish({ offline: true, lastSyncedAt: status.lastSyncedAt });
		// 重启后第一次就离线时，内存里还没有同步时间；从落盘 meta 补上，横幅才能显示数据截止。
		void loadMeta().then((loaded) => {
			publish({ offline: true, lastSyncedAt: loaded.lastSyncedAt });
		});
	};
	const markOnline = () => publish({ offline: false, lastSyncedAt: status.lastSyncedAt });

	const clear = async (): Promise<void> => {
		const prefix = `${await namespace()}:`;
		await ignore(() => store.deletePrefix(prefix));
		meta = null;
		publish({ offline: status.offline, lastSyncedAt: null });
	};

	const loadThrough = async <A extends unknown[], R>(
		keyOf: (...args: A) => Promise<string>,
		load: (...args: A) => Promise<R>,
		fallback?: (key: string) => Promise<R | null>,
		...args: A
	): Promise<R> => {
		const key = await keyOf(...args);
		try {
			const fresh = await load(...args);
			await ignore(async () => {
				await store.set(key, fresh);
				await touch();
			});
			markOnline();
			return fresh;
		} catch (error) {
			if (error instanceof ApiError) {
				if (error.status === 401) await clear();
				throw error;
			}
			const cached = await ignore(() => (fallback ? fallback(key) : store.get<R>(key)));
			if (cached !== null && cached !== undefined) {
				markOffline();
				return cached;
			}
			markOffline();
			throw error;
		}
	};

	const wrap = <A extends unknown[], R>(
		keyOf: (...args: A) => Promise<string>,
		load: (...args: A) => Promise<R>,
		fallback?: (key: string) => Promise<R | null>,
	) => {
		const wrapped = (...args: A) => loadThrough(keyOf, load, fallback, ...args);
		return wrapped;
	};

	const client = Object.assign({}, base) as CachedApiClient;

	client.listNodes = wrap<[], NodeView[]>(
		async () => (await keys()).nodes(),
		() => base.listNodes(),
	);
	client.getNode = wrap<[string], NodeView>(
		async (node) => (await keys()).node(node),
		(node) => base.getNode(node),
	);
	client.getNodeProjects = wrap<[string], NodeProject[]>(
		async (node) => (await keys()).nodeProjects(node),
		(node) => base.getNodeProjects(node),
	);
	client.listProjects = wrap<[], ProjectSummary[]>(
		async () => (await keys()).projects(),
		() => base.listProjects(),
	);
	client.getOverview = wrap<[], OverviewNode[]>(
		async () => (await keys()).overview(),
		() => base.getOverview(),
	);
	client.listSessions = wrap<[string, string?], Session[]>(
		async (node, directory) => (await keys()).sessions(node, directory),
		(node, directory) => base.listSessions(node, directory),
	);
	client.listChildSessions = wrap<[string, string, string?], Session[]>(
		async (node, session, directory) => (await keys()).childSessions(node, session, directory),
		(node, session, directory) => base.listChildSessions(node, session, directory),
	);
	client.listPermissions = wrap<[string, string], PermissionRequest[]>(
		async (node, session) => (await keys()).pending(node, session),
		(node, session) => base.listPermissions(node, session),
	);
	client.listPendingForms = wrap<[string, string], PendingForm[]>(
		async (node, session) => `${(await keys()).pending(node, session)}:forms`,
		(node, session) => base.listPendingForms(node, session),
	);
	client.listNodeForms = wrap<[string, string?], PendingForm[]>(
		async (node) => (await keys()).nodeForms(node),
		(node, directory) => base.listNodeForms(node, directory),
	);
	client.getPreferences = wrap<[], Record<string, string>>(
		async () => (await keys()).preferences(),
		() => base.getPreferences(),
	);

	// 在线成功时把新一页与已有缓存合并，避免只保留最后一页。
	const loadMessages = base.listMessages.bind(base);
	client.listMessages = async (node, session, cursor, limit) => {
		const key = (await keys()).messages(node, session);
		try {
			const page = await loadMessages(node, session, cursor, limit);
			await ignore(async () => {
				const existing = await store.get<CachedMessagePage>(key);
				// 带游标的是更早的一页：incoming 要排在前面，截断时才不会丢掉最新的消息。
				const mergedAll = cursor
					? prependOlder(existing?.messages ?? [], page.messages)
					: mergeTail(existing?.messages ?? [], page.messages);
				const truncated = mergedAll.length > MESSAGE_CACHE_LIMIT;
				const next = truncated
					? undefined
					: cursor
						? (page.next ?? null)
						: existing
							? existing.next
							: (page.next ?? null);
				await store.set(key, {
					messages: truncated ? mergedAll.slice(-MESSAGE_CACHE_LIMIT) : mergedAll,
					next,
				} satisfies CachedMessagePage);
				await touch();
			});
			markOnline();
			return page;
		} catch (error) {
			if (error instanceof ApiError) {
				if (error.status === 401) await clear();
				throw error;
			}
			const cached = await ignore(() => store.get<MessagePage>(key));
			if (cached) {
				markOffline();
				return { messages: cached.messages, next: undefined, previous: undefined };
			}
			markOffline();
			throw error;
		}
	};

	client.me = async () => {
		try {
			const me = await base.me();
			await ignore(async () => {
				const previous = await loadMeta();
				const accountID = me.user?.id ?? me.user?.email ?? null;
				if (previous.accountID && previous.accountID !== accountID) await clear();
				await saveMeta({ authenticatedAt: Date.now(), accountID });
			});
			markOnline();
			if (!prefetching) {
				prefetching = true;
				void cache.prefetch().finally(() => {
					prefetching = false;
				});
			}
			return me;
		} catch (error) {
			if (error instanceof ApiError && error.status === 401) await clear();
			throw error;
		}
	};

	client.logout = async () => {
		try {
			return await base.logout();
		} finally {
			await clear();
		}
	};

	for (const name of BLOCKED_WRITES) {
		const original = (base as unknown as Record<string, (...args: unknown[]) => Promise<unknown>>)[
			name
		];
		if (!original) continue;
		(client as unknown as Record<string, (...args: unknown[]) => Promise<unknown>>)[name] = async (
			...args
		) => {
			if (status.offline) throw new Error("当前离线，无法执行该操作");
			try {
				return await original.apply(base, args);
			} catch (error) {
				if (error instanceof ApiError) throw error;
				markOffline();
				throw new Error("当前网络不可用，无法执行该操作");
			}
		};
	}

	const cache: CacheSource = {
		getStatus: () => status,
		subscribe(listener) {
			listeners.add(listener);
			return () => listeners.delete(listener);
		},
		async hasCache() {
			const stored = await loadMeta();
			if (stored.authenticatedAt === null) return false;
			const all = await ignore(async () => store.keys(`${await namespace()}:`));
			if (!all) return false;
			const metaKey = (await keys()).meta();
			return all.some((key) => key !== metaKey);
		},
		clear,
		markOffline,
		async pruneStale(maxAgeMs = DEFAULT_MAX_AGE_MS) {
			const stored = await ignore(async () => store.get<Meta>((await keys()).meta()));
			if (stored?.lastSyncedAt != null && Date.now() - stored.lastSyncedAt < maxAgeMs) return;
			await clear();
		},
		async readMessages(node, session) {
			const cached = await ignore(async () =>
				store.get<CachedMessagePage>((await keys()).messages(node, session)),
			);
			if (!cached) return null;
			return { messages: cached.messages, next: cached.next, previous: undefined };
		},
		async replaceMessages(node, session, page) {
			const key = (await keys()).messages(node, session);
			await ignore(async () => {
				await store.set(key, {
					messages: page.messages.slice(-MESSAGE_CACHE_LIMIT),
					next: page.next,
				} satisfies CachedMessagePage);
				await touch();
			});
		},
		prefetch() {
			const port: PrefetchPort = {
				listNodes: () => client.listNodes(),
				getNodeProjects: (node) => client.getNodeProjects(node),
				listSessions: (node, directory) => client.listSessions(node, directory),
				listMessages: (node, session) => client.listMessages(node, session, undefined, 20),
				async hasMessages(node, session) {
					const key = (await keys()).messages(node, session);
					return (await ignore(() => store.get(key))) != null;
				},
				async getPrefetchedAt() {
					return (await loadMeta()).prefetchedAt;
				},
				setPrefetchedAt: (at) => saveMeta({ prefetchedAt: at }),
			};
			return runPrefetch(port);
		},
	};

	client.cache = cache;
	return client;
}
