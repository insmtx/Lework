import {
	closeSync,
	existsSync,
	mkdirSync,
	openSync,
	readFileSync,
	rmSync,
	writeFileSync,
} from "node:fs";
import { join } from "node:path";
import type { LocalNodeState } from "../shared/desktop-config";
import {
	createKillTree,
	defaultIsAlive,
	defaultSpawn,
	readPidFile,
	removeFile,
} from "./local-backend";

export interface RemoteNodeDeps {
	platform?: NodeJS.Platform;
	isAlive?: (pid: number) => boolean;
	killTree?: (pid: number) => Promise<void>;
	sleep?: (ms: number) => Promise<void>;
	spawnAgent?: (command: string, args: string[], logPath: string) => { pid?: number };
	startTimeoutMs?: number;
	pollIntervalMs?: number;
}

export interface RemoteNodePaths {
	dir: string;
	configPath: string;
	credentialFile: string;
	nodeIDFile: string;
	stateFile: string;
	pidFile: string;
	logFile: string;
}

export function remoteNodePaths(userDataDir: string): RemoteNodePaths {
	const dir = join(userDataDir, "remote");
	return {
		dir,
		configPath: join(dir, "agent.yaml"),
		credentialFile: join(dir, "node.credential"),
		nodeIDFile: join(dir, "node.id"),
		stateFile: join(dir, "state.json"),
		pidFile: join(dir, "agent.pid"),
		logFile: join(dir, "agent.log"),
	};
}

function normalizeServer(value: string): string {
	return value.trim().replace(/\/+$/, "");
}

/** 控制面 HTTP(S) 基地址转节点 agent 拨号 WS(S) 地址，保留子路径部署前缀。 */
export function toAgentConnectURL(controlPlaneBaseURL: string): string {
	const trimmed = normalizeServer(controlPlaneBaseURL);
	let url: URL;
	try {
		url = new URL(trimmed);
	} catch {
		throw new Error("控制面地址无效");
	}
	if (url.protocol !== "http:" && url.protocol !== "https:") {
		throw new Error("控制面地址必须是 http(s) 地址");
	}
	url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
	url.search = "";
	url.hash = "";
	const path = url.pathname.replace(/\/+$/, "").replace(/\/v1$/, "");
	url.pathname = `${path}/api/agent/connect`;
	return url.toString();
}

/** 生成远程本机节点配置；工作目录放开，但保留 home 作为 UI 默认目录。 */
export function buildRemoteAgentConfigYAML(input: {
	controlPlaneURL: string;
	credentialFile: string;
	nodeName: string;
	workspaceRoots: string[];
}): string {
	const roots = input.workspaceRoots.map((root) => `  - ${JSON.stringify(root)}`).join("\n");
	return [
		`control_plane_url: ${JSON.stringify(input.controlPlaneURL)}`,
		`credential_file: ${JSON.stringify(input.credentialFile)}`,
		`node_name: ${JSON.stringify(input.nodeName)}`,
		"workspace_roots:",
		roots,
		"workspace_unrestricted: true",
		"",
	].join("\n");
}

function defaultSleep(ms: number): Promise<void> {
	return new Promise((resolve) => setTimeout(resolve, ms));
}

function readText(path: string): string | null {
	try {
		const value = readFileSync(path, "utf8").trim();
		return value || null;
	} catch {
		return null;
	}
}

function readServer(path: string): string | null {
	const raw = readText(path);
	if (!raw) return null;
	try {
		const parsed = JSON.parse(raw) as { server?: unknown };
		return typeof parsed.server === "string" && parsed.server.trim() ? parsed.server.trim() : null;
	} catch {
		return null;
	}
}

function spawnWithLog(command: string, args: string[], logPath: string): { pid?: number } {
	mkdirSync(join(logPath, ".."), { recursive: true });
	const logFd = openSync(logPath, "a", 0o600);
	try {
		return defaultSpawn(
			command,
			args,
			{ windowsHide: true, stdio: ["ignore", logFd, logFd] },
			logPath,
		);
	} finally {
		closeSync(logFd);
	}
}

/** 读取远程本机节点当前状态；只依赖文件与 PID 存活，不访问控制面。 */
export function getRemoteNodeState(userDataDir: string, deps: RemoteNodeDeps = {}): LocalNodeState {
	const paths = remoteNodePaths(userDataDir);
	const isAlive = deps.isAlive ?? defaultIsAlive;
	const server = readServer(paths.stateFile);
	if (!server) return { phase: "idle" };
	const configExists = existsSync(paths.configPath);
	const credentialExists = existsSync(paths.credentialFile);
	if (!configExists && !credentialExists) return { phase: "idle" };
	const nodeID = readText(paths.nodeIDFile) ?? undefined;
	const pid = readPidFile(paths.pidFile);
	const alive = pid !== null && isAlive(pid);
	if (alive) {
		if (credentialExists && nodeID) return { phase: "running", nodeID, server };
		return { phase: "starting", server };
	}
	return {
		phase: credentialExists || configExists ? "stopped" : "idle",
		nodeID,
		server,
	};
}

async function stopRecordedProcess(paths: RemoteNodePaths, opts: RemoteNodeDeps): Promise<void> {
	const platform = opts.platform ?? process.platform;
	const isAlive = opts.isAlive ?? defaultIsAlive;
	const sleep = opts.sleep ?? defaultSleep;
	const killTree = opts.killTree ?? createKillTree(platform, isAlive, sleep);
	const pid = readPidFile(paths.pidFile);
	if (pid !== null && isAlive(pid)) {
		await killTree(pid);
	}
	removeFile(paths.pidFile);
}

/** 只停止远程本机节点进程；APP 退出与模式切换保留凭证，下次同服务器自动恢复。 */
export async function stopRemoteNodeProcess(
	userDataDir: string,
	deps: RemoteNodeDeps = {},
): Promise<void> {
	await stopRecordedProcess(remoteNodePaths(userDataDir), deps);
}

function removeRemoteIdentityFiles(paths: RemoteNodePaths, keepConfig: boolean): void {
	for (const file of [
		paths.credentialFile,
		paths.nodeIDFile,
		join(paths.dir, "node.claim"),
		paths.stateFile,
		paths.pidFile,
	]) {
		rmSync(file, { force: true });
	}
	if (!keepConfig) rmSync(paths.configPath, { force: true });
}

/** 停止本机节点并清理本地身份文件，返回节点 ID 供渲染层删除远端记录。 */
export async function stopRemoteNode(
	userDataDir: string,
	opts: RemoteNodeDeps & { keepConfig?: boolean } = {},
): Promise<{ nodeID?: string }> {
	const paths = remoteNodePaths(userDataDir);
	const nodeID = readText(paths.nodeIDFile) ?? undefined;
	await stopRecordedProcess(paths, opts);
	removeRemoteIdentityFiles(paths, opts.keepConfig === true);
	return { nodeID };
}

/** 停进程并清理全部身份（登出 / 切换服务器），不删除远端节点记录。 */
export async function clearRemoteNode(
	userDataDir: string,
	opts: RemoteNodeDeps = {},
): Promise<{ nodeID?: string }> {
	return stopRemoteNode(userDataDir, opts);
}

export async function joinRemoteNode(input: {
	binary: string;
	userDataDir: string;
	controlPlaneBaseURL: string;
	code: string;
	nodeName: string;
	homeDir: string;
	deps?: RemoteNodeDeps;
}): Promise<LocalNodeState> {
	const deps = input.deps ?? {};
	const platform = deps.platform ?? process.platform;
	const isAlive = deps.isAlive ?? defaultIsAlive;
	const sleep = deps.sleep ?? defaultSleep;
	const spawnAgent = deps.spawnAgent ?? spawnWithLog;
	const paths = remoteNodePaths(input.userDataDir);
	const code = input.code.trim();
	if (!code) throw new Error("配对码不能为空");
	const server = normalizeServer(input.controlPlaneBaseURL);
	const controlPlaneURL = toAgentConnectURL(server);

	await stopRecordedProcess(paths, { ...deps, platform, isAlive, sleep });
	mkdirSync(paths.dir, { recursive: true });
	removeRemoteIdentityFiles(paths, true);
	writeFileSync(
		paths.configPath,
		buildRemoteAgentConfigYAML({
			controlPlaneURL,
			credentialFile: paths.credentialFile,
			nodeName: input.nodeName,
			workspaceRoots: [input.homeDir],
		}),
		{ mode: 0o600 },
	);
	writeFileSync(paths.stateFile, `${JSON.stringify({ server }, null, 2)}\n`, { mode: 0o600 });

	const child = spawnAgent(
		input.binary,
		["agent", "--config", paths.configPath, "--code", code],
		paths.logFile,
	);
	if (!child.pid) throw new Error(`无法启动本机节点，请查看日志：${paths.logFile}`);
	writeFileSync(paths.pidFile, String(child.pid), { mode: 0o600 });

	const timeoutMs = deps.startTimeoutMs ?? 15_000;
	const pollIntervalMs = Math.max(1, deps.pollIntervalMs ?? 200);
	for (let waited = 0; waited < timeoutMs; waited += pollIntervalMs) {
		if (!isAlive(child.pid)) {
			throw new Error(`本机节点启动失败，请查看日志：${paths.logFile}`);
		}
		const state = getRemoteNodeState(input.userDataDir, { ...deps, platform, isAlive });
		if (state.phase === "running") return state;
		await sleep(pollIntervalMs);
	}
	return getRemoteNodeState(input.userDataDir, { ...deps, platform, isAlive });
}

/** 启动已绑定的远程本机节点；服务器不一致或缺少凭证时清理本地身份。 */
export async function startExistingRemoteNode(input: {
	binary: string;
	userDataDir: string;
	controlPlaneBaseURL: string;
	homeDir: string;
	deps?: RemoteNodeDeps;
}): Promise<LocalNodeState> {
	const deps = input.deps ?? {};
	const platform = deps.platform ?? process.platform;
	const isAlive = deps.isAlive ?? defaultIsAlive;
	const sleep = deps.sleep ?? defaultSleep;
	const spawnAgent = deps.spawnAgent ?? spawnWithLog;
	const paths = remoteNodePaths(input.userDataDir);
	const server = normalizeServer(input.controlPlaneBaseURL);
	const recorded = readServer(paths.stateFile);
	const hasCredential = existsSync(paths.credentialFile) && existsSync(paths.configPath);

	if (!recorded || recorded !== server || !hasCredential) {
		// "连谁算谁的"：本地身份只对当前服务器有效，换服务器后旧身份作废。
		await clearRemoteNode(input.userDataDir, { ...deps, platform, isAlive, sleep });
		return { phase: "idle" };
	}
	const current = getRemoteNodeState(input.userDataDir, { ...deps, platform, isAlive });
	if (current.phase === "running" || current.phase === "starting") return current;
	removeFile(paths.pidFile);
	const child = spawnAgent(input.binary, ["agent", "--config", paths.configPath], paths.logFile);
	if (!child.pid) throw new Error(`无法启动本机节点，请查看日志：${paths.logFile}`);
	writeFileSync(paths.pidFile, String(child.pid), { mode: 0o600 });
	return {
		phase: "starting",
		server,
		...(readText(paths.nodeIDFile) ? { nodeID: readText(paths.nodeIDFile) ?? undefined } : {}),
	};
}
