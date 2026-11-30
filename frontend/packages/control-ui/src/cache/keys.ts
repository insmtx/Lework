/** CacheKeys 是某个控制面命名空间下全部缓存 key 的构造器。 */
export interface CacheKeys {
	meta(): string;
	nodes(): string;
	node(id: string): string;
	projects(): string;
	nodeProjects(id: string): string;
	overview(): string;
	sessions(node: string, directory?: string): string;
	childSessions(node: string, session: string, directory?: string): string;
	messages(node: string, session: string): string;
	pending(node: string, session: string): string;
	nodeForms(node: string): string;
	preferences(): string;
}

/**
 * resolveNamespace 把控制面地址映射成固定长度的缓存命名空间。
 *
 * 桌面端页面 origin 恒为本地反代地址，不能拿它当键，否则所有服务器会
 * 共用一个缓存库；地址为空时（Web 未配置）才退回 origin。
 */
export async function resolveNamespace(address: string | null, origin: string): Promise<string> {
	const key = (address ?? origin).trim().replace(/\/+$/, "").replace(/\/v1$/, "");
	const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(key));
	return [...new Uint8Array(digest)]
		.map((byte) => byte.toString(16).padStart(2, "0"))
		.join("")
		.slice(0, 16);
}

/** cacheKeys 统一拼接命名空间前缀，便于按前缀整体清理。 */
export function cacheKeys(namespace: string): CacheKeys {
	const prefix = `${namespace}:`;
	return {
		meta: () => `${prefix}meta`,
		nodes: () => `${prefix}nodes`,
		node: (id) => `${prefix}node:${id}`,
		projects: () => `${prefix}projects`,
		nodeProjects: (id) => `${prefix}node-projects:${id}`,
		overview: () => `${prefix}overview`,
		sessions: (node, directory) => `${prefix}sessions:${node}:${directory ?? ""}`,
		childSessions: (node, session, directory) =>
			`${prefix}child-sessions:${node}:${session}:${directory ?? ""}`,
		messages: (node, session) => `${prefix}messages:${node}:${session}`,
		pending: (node, session) => `${prefix}pending:${node}:${session}`,
		nodeForms: (node) => `${prefix}node-forms:${node}`,
		preferences: () => `${prefix}preferences`,
	};
}
