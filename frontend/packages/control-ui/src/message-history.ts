import type { Message } from "@lework/api";

export const MESSAGE_PAGE_LIMIT = 50;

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

/** prependOlder 把更早一页去重后放到当前消息前。 */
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
