/** PrefetchPort 是预取需要的客户端能力，抽出来便于用假客户端测试。 */
export interface PrefetchPort {
	me(): Promise<unknown>;
	listNodes(): Promise<{ id: string }[]>;
	getNodeProjects(node: string): Promise<{ canonical: string }[]>;
	listSessions(node: string, directory?: string): Promise<{ id: string }[]>;
	listMessages(node: string, session: string): Promise<unknown>;
	hasMessages(node: string, session: string): Promise<boolean>;
	getPrefetchedAt(): Promise<number | null>;
	setPrefetchedAt(at: number): Promise<void>;
}

const PREFETCH_INTERVAL_MS = 60 * 60 * 1000;
const MAX_SESSIONS = 300;
const CONCURRENCY = 3;

// 只有「拿不到响应」才算网络故障；HTTP 错误与单会话异常都只跳过当前项。
function isNetworkError(error: unknown): boolean {
	return (
		error instanceof TypeError || (error instanceof DOMException && error.name === "AbortError")
	);
}

/**
 * runPrefetch 在后台把每个会话的首页消息写入缓存。
 *
 * 在线时按「节点 → 项目目录 → 会话」枚举；单轮限 300 个会话、并发 3，
 * 避免首轮把控制面打满。网络故障立即停止，一小时内不重试；单会话失败继续。
 */
export async function runPrefetch(port: PrefetchPort, now = Date.now()): Promise<void> {
	const last = await port.getPrefetchedAt().catch(() => null);
	if (last != null && now - last < PREFETCH_INTERVAL_MS) return;

	try {
		await port.me();
	} catch {
		return;
	}

	let stopped = false;
	const targets: { node: string; session: string }[] = [];

	try {
		const nodes = await port.listNodes();
		outer: for (const node of nodes) {
			let directories: string[];
			try {
				directories = (await port.getNodeProjects(node.id)).map((project) => project.canonical);
			} catch (error) {
				if (isNetworkError(error)) {
					stopped = true;
					break;
				}
				continue;
			}
			for (const directory of directories) {
				let sessions: { id: string }[];
				try {
					sessions = await port.listSessions(node.id, directory);
				} catch (error) {
					if (isNetworkError(error)) {
						stopped = true;
						break outer;
					}
					continue;
				}
				for (const session of sessions) {
					targets.push({ node: node.id, session: session.id });
					if (targets.length >= MAX_SESSIONS) break outer;
				}
			}
		}
	} catch {
		stopped = true;
	}

	let index = 0;
	const worker = async () => {
		while (!stopped && index < targets.length) {
			const target = targets[index++];
			if (!target) continue;
			try {
				if (await port.hasMessages(target.node, target.session)) continue;
				await port.listMessages(target.node, target.session);
			} catch (error) {
				if (isNetworkError(error)) stopped = true;
			}
		}
	};
	await Promise.all(Array.from({ length: Math.min(CONCURRENCY, targets.length) }, () => worker()));

	if (!stopped) await port.setPrefetchedAt(now).catch(() => undefined);
}
