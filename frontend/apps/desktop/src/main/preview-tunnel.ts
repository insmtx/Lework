import { createServer, connect as netConnect, type Server, type Socket } from "node:net";
import WebSocket from "ws";

/**
 * 桌面端把 `http://localhost:<port>` 原始 URL 还原到节点上：
 * 本机监听同一个端口，每条浏览器 TCP 连接经控制面转到节点回环端口。
 * 链接、Cookie、重定向和 HMR 都不需要改写。
 */

const LOOPBACK_HOSTS = new Set(["localhost", "127.0.0.1", "[::1]", "::1"]);

/** 页面与 HMR 都关闭后，端口空闲这么久才释放。 */
const IDLE_RELEASE_MS = 60_000;

/** 探测本机端口是否已有服务；超过这个时间按没有处理。 */
const PROBE_TIMEOUT_MS = 300;

export type LoopbackPreview = {
	port: number;
	host: string;
	url: string;
};

/**
 * parseLoopbackPreviewURL 只放行 http + 回环主机 + 显式端口。
 *
 * 与渲染层 `isLocalPreviewLink` 保持同一规则：https 自签证书、无端口链接和
 * `0.0.0.0` 都不进入隧道。
 */
export function parseLoopbackPreviewURL(raw: string): LoopbackPreview | null {
	let url: URL;
	try {
		url = new URL(raw);
	} catch {
		return null;
	}
	if (url.protocol !== "http:") return null;
	if (!LOOPBACK_HOSTS.has(url.hostname)) return null;
	if (!url.port) return null;
	const port = Number(url.port);
	if (!Number.isInteger(port) || port < 1 || port > 65535) return null;
	return { port, host: url.hostname, url: url.toString() };
}

/** mergeCookieHeader 按名字去重，后者覆盖前者，空值跳过。 */
export function mergeCookieHeader(lists: { name: string; value: string }[][]): string {
	const merged = new Map<string, string>();
	for (const list of lists) {
		for (const cookie of list) {
			if (!cookie.name || !cookie.value) continue;
			merged.set(cookie.name, cookie.value);
		}
	}
	return [...merged].map(([name, value]) => `${name}=${value}`).join("; ");
}

export type PortClaim = "available" | "reuse" | "conflict";

/**
 * claimPort 决定一个端口能否复用：不同节点不能静默抢占，否则会打开错机器的
 * 项目。
 */
export function claimPort(owner: string | undefined, nodeID: string): PortClaim {
	if (!owner) return "available";
	return owner === nodeID ? "reuse" : "conflict";
}

/** tunnelWebSocketURL 把控制面基地址换成隧道 WS 地址。 */
export function tunnelWebSocketURL(base: string, nodeID: string, port: number): string {
	const url = new URL(base);
	url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
	url.pathname = `/api/nodes/${encodeURIComponent(nodeID)}/tunnel/${port}/ws`;
	url.search = "";
	url.hash = "";
	return url.toString();
}

/**
 * describeTunnelHTTPError 把控制面的拒绝翻成用户能读懂的原因。
 * 401 表示桌面端还没登录；409 的 code 区分离线、能力缺失与并发上限。
 */
export function describeTunnelHTTPError(status: number, body: string): string {
	if (status === 401) return "请先登录 Lework，再预览节点页面。";
	let code = "";
	try {
		const parsed = JSON.parse(body) as { code?: unknown };
		if (typeof parsed.code === "string") code = parsed.code;
	} catch {
		// 非 JSON 响应按纯状态码处理。
	}
	if (code === "not_found") return "节点不存在或尚未认领，请先在 Lework 里认领该节点。";
	if (code === "node_offline") return "节点已离线，请等节点重新连接后再试。";
	if (code === "capability_unavailable") return "节点 agent 版本过旧，升级后再试。";
	if (code === "tunnel_limit") return "该节点的预览连接过多，请关闭一些页面后再试。";
	return `控制面返回 HTTP ${status}。`;
}

export type PreviewTunnelDeps = {
	controlPlaneBaseURL: () => string;
	cookieSources: () => string[];
	cookiesFor: (urls: string[]) => Promise<{ name: string; value: string }[]>;
	openExternal: (url: string) => Promise<void>;
	showError: (title: string, message: string) => void;
};

export type PreviewTunnelManager = {
	preview: (nodeID: string, rawURL: string) => Promise<boolean>;
	close: () => Promise<void>;
};

type Entry = {
	nodeID: string;
	port: number;
	servers: Server[];
	sockets: Set<Socket>;
	webSockets: Set<WebSocket>;
	idleTimer: ReturnType<typeof setTimeout> | null;
};

/** probeHost 判断某地址族上的端口是否已有本机服务监听。 */
function probeHost(host: string, port: number): Promise<boolean> {
	return new Promise((resolve) => {
		const socket = netConnect({ host, port });
		let settled = false;
		const done = (listening: boolean) => {
			if (settled) return;
			settled = true;
			socket.destroy();
			resolve(listening);
		};
		socket.setTimeout(PROBE_TIMEOUT_MS);
		socket.once("connect", () => done(true));
		socket.once("timeout", () => done(false));
		socket.once("error", () => done(false));
	});
}

/** probeLocalPort 只监听回环；任一地址族已占用就算本机已有服务。 */
async function probeLocalPort(port: number): Promise<boolean> {
	const [v4, v6] = await Promise.all([probeHost("127.0.0.1", port), probeHost("::1", port)]);
	return v4 || v6;
}

function isAddressUnavailable(error: unknown): boolean {
	const code = (error as { code?: string } | null)?.code;
	return code === "EADDRNOTAVAIL" || code === "EAFNOSUPPORT";
}

export function createPreviewTunnelManager(deps: PreviewTunnelDeps): PreviewTunnelManager {
	const entries = new Map<number, Entry>();

	function scheduleIdle(entry: Entry): void {
		if (entry.idleTimer) clearTimeout(entry.idleTimer);
		entry.idleTimer = setTimeout(() => closeEntry(entry), IDLE_RELEASE_MS);
		entry.idleTimer.unref?.();
	}

	function closeEntry(entry: Entry): void {
		if (entries.get(entry.port) === entry) entries.delete(entry.port);
		if (entry.idleTimer) clearTimeout(entry.idleTimer);
		for (const ws of entry.webSockets) ws.terminate();
		for (const socket of entry.sockets) socket.destroy();
		for (const server of entry.servers) server.close();
	}

	function listen(entry: Entry, host: string): Promise<Server> {
		return new Promise((resolve, reject) => {
			const server = createServer((socket) => void bridge(entry, socket));
			server.once("error", reject);
			server.listen(entry.port, host, () => {
				server.off("error", reject);
				// 监听之后的错误（例如端口被系统回收）关闭整个预览，避免带着
				// 半个监听器继续运行。
				server.on("error", () => closeEntry(entry));
				resolve(server);
			});
		});
	}

	async function startServers(entry: Entry): Promise<void> {
		entry.servers.push(await listen(entry, "127.0.0.1"));
		try {
			entry.servers.push(await listen(entry, "::1"));
		} catch (error) {
			if (!isAddressUnavailable(error)) {
				for (const server of entry.servers) server.close();
				entry.servers = [];
				throw error;
			}
		}
	}

	async function bridge(entry: Entry, socket: Socket): Promise<void> {
		if (entry.idleTimer) clearTimeout(entry.idleTimer);
		entry.sockets.add(socket);
		socket.once("close", () => {
			entry.sockets.delete(socket);
			if (entry.sockets.size === 0) scheduleIdle(entry);
		});

		let ws: WebSocket;
		try {
			const cookies = await deps.cookiesFor(deps.cookieSources());
			const cookie = mergeCookieHeader([cookies]);
			ws = new WebSocket(tunnelWebSocketURL(deps.controlPlaneBaseURL(), entry.nodeID, entry.port), {
				headers: cookie ? { Cookie: cookie } : {},
			});
		} catch {
			socket.destroy();
			return;
		}
		entry.webSockets.add(ws);

		ws.on("open", () => {
			socket.on("data", (chunk: Buffer) => {
				if (ws.readyState === WebSocket.OPEN) ws.send(chunk);
			});
			socket.once("end", () => ws.close());
			socket.once("close", () => ws.terminate());
			socket.once("error", () => ws.terminate());
		});
		ws.on("message", (data, isBinary) => {
			if (!isBinary) {
				// 控制面在 tunnel.open 失败时发文本错误帧；其余情况只有二进制数据。
				deps.showError("预览失败", "无法连接节点上的服务，请确认该端口已启动。");
				socket.destroy();
				ws.terminate();
				return;
			}
			const chunk = Buffer.isBuffer(data)
				? data
				: Array.isArray(data)
					? Buffer.concat(data)
					: Buffer.from(data);
			if (!socket.write(chunk)) {
				ws.pause();
				socket.once("drain", () => ws.resume());
			}
		});
		// end() 而不是 destroy()：远端刚发的数据可能还在 send buffer 里，
		// 立即销毁会截断最后一段响应。
		ws.on("close", () => socket.end());
		ws.on("error", () => socket.destroy());
		ws.on("unexpected-response", (_request, response) => {
			let body = "";
			response.setEncoding("utf8");
			response.on("data", (chunk: string) => {
				if (body.length < 4096) body += chunk;
			});
			response.on("end", () => {
				deps.showError("预览连接失败", describeTunnelHTTPError(response.statusCode ?? 0, body));
				socket.destroy();
			});
			response.on("error", () => {
				deps.showError("预览连接失败", `控制面返回 HTTP ${response.statusCode ?? "错误"}。`);
				socket.destroy();
			});
		});
	}

	async function preview(nodeID: string, rawURL: string): Promise<boolean> {
		const parsed = parseLoopbackPreviewURL(rawURL);
		if (!parsed) return false;

		const existing = entries.get(parsed.port);
		const claim = claimPort(existing?.nodeID, nodeID);
		if (claim === "conflict") {
			deps.showError(
				"端口已被占用",
				`端口 ${parsed.port} 已被另一个节点的预览占用，请先关闭那个页面再试。`,
			);
			return true;
		}
		if (claim === "reuse" && existing) {
			if (existing.idleTimer) clearTimeout(existing.idleTimer);
			if (existing.sockets.size === 0) scheduleIdle(existing);
			await deps.openExternal(parsed.url);
			return true;
		}

		if (await probeLocalPort(parsed.port)) {
			// 本机已经在跑同端口服务（本地模式或用户自己的 dev server），
			// 直接打开本地地址，不建隧道。
			await deps.openExternal(parsed.url);
			return true;
		}

		const entry: Entry = {
			nodeID,
			port: parsed.port,
			servers: [],
			sockets: new Set(),
			webSockets: new Set(),
			idleTimer: null,
		};
		entries.set(entry.port, entry);
		try {
			await startServers(entry);
		} catch (error) {
			entries.delete(entry.port);
			const message = error instanceof Error ? error.message : String(error);
			deps.showError("无法启动预览", `端口 ${parsed.port} 监听失败：${message}`);
			return true;
		}
		scheduleIdle(entry);
		await deps.openExternal(parsed.url);
		return true;
	}

	async function close(): Promise<void> {
		const all = [...entries.values()];
		entries.clear();
		for (const entry of all) closeEntry(entry);
	}

	return { preview, close };
}
