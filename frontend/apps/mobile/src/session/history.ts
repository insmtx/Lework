import type { Message } from "@lework/api";

export const MESSAGE_PAGE_LIMIT = 50;

export interface SessionHistorySnapshot {
	messages: Message[];
	/** undefined 表示游标未知（例如缓存曾被截断），null 表示已翻到最早。 */
	next: string | null | undefined;
}

export interface SessionHistoryCache {
	get(key: string): SessionHistorySnapshot | undefined;
	set(key: string, value: SessionHistorySnapshot): void;
	delete(key: string): void;
	clear(): void;
}

/** mergeTail 以最新一页覆盖同 ID 消息并追加新消息，保留已加载的旧页顺序。 */
export function mergeTail(current: Message[], page: Message[]): Message[] {
	const incoming = new Map(page.map((message) => [message.id, message]));
	const seen = new Set<string>();
	const merged = current.map((message) => {
		seen.add(message.id);
		return incoming.get(message.id) ?? message;
	});
	for (const message of page) {
		if (seen.has(message.id)) continue;
		seen.add(message.id);
		merged.push(message);
	}
	return merged;
}

/** prependOlder 把更早一页去重后放到当前消息前，重复 ID 保留当前版本。 */
export function prependOlder(current: Message[], older: Message[]): Message[] {
	const merged = new Map<string, Message>();
	for (const message of older) merged.set(message.id, message);
	for (const message of current) merged.set(message.id, message);
	return [...merged.values()];
}

/** nextAfterTail 只在尾页游标未知（undefined）时采纳最新页游标，已耗尽（null）保持 null。 */
export function nextAfterTail(
	current: string | null | undefined,
	pageNext?: string | null,
): string | null {
	return current === undefined ? (pageNext ?? null) : current;
}

/** hasTailOverlap 判断尾页刷新是否与当前消息连续，空集合视为连续。 */
export function hasTailOverlap(current: Message[], page: Message[]): boolean {
	if (current.length === 0 || page.length === 0) return true;
	const ids = new Set(current.map((message) => message.id));
	return page.some((message) => ids.has(message.id));
}

/**
 * createSessionHistoryCache 创建运行期 LRU 缓存。
 *
 * Map 的插入顺序即使用顺序：get 命中时先删再插移到末尾，超限淘汰第一个 key。
 */
export function createSessionHistoryCache(maxSessions = 20): SessionHistoryCache {
	const entries = new Map<string, SessionHistorySnapshot>();
	return {
		get(key) {
			const value = entries.get(key);
			if (value === undefined) return undefined;
			entries.delete(key);
			entries.set(key, value);
			return value;
		},
		set(key, value) {
			if (entries.has(key)) entries.delete(key);
			entries.set(key, value);
			while (entries.size > maxSessions) {
				const oldest = entries.keys().next().value;
				if (oldest === undefined) break;
				entries.delete(oldest);
			}
		},
		delete(key) {
			entries.delete(key);
		},
		clear() {
			entries.clear();
		},
	};
}

const historyCache = createSessionHistoryCache();

/** 运行期会话消息缓存：只活在内存里，不落盘。 */
export const sessionHistoryCache = historyCache;

/** clearSessionHistoryCache 清空全部会话缓存，登录态失效或切换账号时调用。 */
export function clearSessionHistoryCache(): void {
	historyCache.clear();
}
