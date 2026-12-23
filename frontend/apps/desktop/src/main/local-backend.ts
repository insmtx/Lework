import { execFile, spawn } from "node:child_process";
import {
	appendFileSync,
	closeSync,
	existsSync,
	mkdirSync,
	openSync,
	readFileSync,
	rmSync,
	writeFileSync,
} from "node:fs";
import { homedir, hostname } from "node:os";
import { join } from "node:path";

/**
 * 桌面内置本机后端固定监听这个端口：本地渲染源与 sidecar 之间的地址必须可预测，
 * 否则每次启动都要把新地址写回 userData 与渲染层配置。
 */
export const LOCAL_BACKEND_PORT = 47831;

export const LOCAL_BACKEND_URL = `http://127.0.0.1:${LOCAL_BACKEND_PORT}`;

/** ResolveLocalBackendBinaryInput 是解析 sidecar 路径所需的进程上下文。 */
export interface ResolveLocalBackendBinaryInput {
	isPackaged: boolean;
	resourcesPath: string;
	platform: NodeJS.Platform;
	env: Record<string, string | undefined>;
}

/** buildLocalBackendArgs 生成本机后端启动参数；配置与数据库都放在 userData，不碰全局配置。 */
export function buildLocalBackendArgs(input: { configPath: string; dbPath: string }): string[] {
	return ["--local", "--config", input.configPath, "--db", input.dbPath];
}

/** buildDesktopConfigYAML 生成 sidecar 专用配置，每个值都用 JSON 字符串，能安全表示 Windows 路径。 */
export function buildDesktopConfigYAML(input: {
	listen: string;
	tokenFile: string;
	controlPlaneURL: string;
	credentialFile: string;
	nodeName: string;
	workspaceRoots: string[];
}): string {
	const roots = input.workspaceRoots.map((root) => `    - ${JSON.stringify(root)}`).join("\n");
	return [
		"controlplane:",
		`  listen: ${JSON.stringify(input.listen)}`,
		`  token_file: ${JSON.stringify(input.tokenFile)}`,
		"",
		"agent:",
		`  control_plane_url: ${JSON.stringify(input.controlPlaneURL)}`,
		`  credential_file: ${JSON.stringify(input.credentialFile)}`,
		`  node_name: ${JSON.stringify(input.nodeName)}`,
		"  workspace_roots:",
		roots,
		"  workspace_unrestricted: true",
		"",
	].join("\n");
}

/**
 * ensureDesktopConfigFile 在 userData 下准备 sidecar 配置。
 *
 * 用 `wx` 独占创建：已经存在的文件可能被用户改过，不能覆盖；只把 EEXIST 当作成功。
 */
export function ensureDesktopConfigFile(
	userDataDir: string,
	opts: { hostname: string; homeDir: string },
): void {
	mkdirSync(userDataDir, { recursive: true });
	const content = buildDesktopConfigYAML({
		listen: `127.0.0.1:${LOCAL_BACKEND_PORT}`,
		tokenFile: join(userDataDir, "enrollment.token"),
		controlPlaneURL: `ws://127.0.0.1:${LOCAL_BACKEND_PORT}/api/agent/connect`,
		credentialFile: join(userDataDir, "node.credential"),
		nodeName: opts.hostname,
		workspaceRoots: [opts.homeDir],
	});
	try {
		writeFileSync(join(userDataDir, "desktop.yaml"), content, { flag: "wx", mode: 0o600 });
	} catch (error) {
		if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
	}
}

/**
 * resolveLocalBackendBinary 给出 sidecar 路径。
 *
 * macOS 本轮不打包 sidecar，直接返回 null 让界面隐藏本机模式；dev 覆盖只对非打包构建生效，
 * 避免测试环境变量影响正式安装包。
 */
export function resolveLocalBackendBinary(input: ResolveLocalBackendBinaryInput): string | null {
	if (input.platform === "darwin") return null;
	if (!input.isPackaged) return input.env.LEWORK_LOCAL_BINARY ?? null;
	return join(input.resourcesPath, "bin", input.platform === "win32" ? "lework.exe" : "lework");
}

/** localBackendBinary 解析路径后再确认文件存在，缺失时按不可用处理。 */
export function localBackendBinary(input: ResolveLocalBackendBinaryInput): string | null {
	const binary = resolveLocalBackendBinary(input);
	return binary !== null && existsSync(binary) ? binary : null;
}

type OpenCodeProbeRunner = (binary: string) => Promise<unknown>;

function runOpenCodeVersion(binary: string): Promise<string> {
	return new Promise((resolve, reject) => {
		execFile(binary, ["--version"], { timeout: 2000, windowsHide: true }, (error, stdout) => {
			if (error) reject(error);
			else resolve(stdout);
		});
	});
}

/**
 * probeOpenCode 只做启动前预检：缺失不算错误，其他失败也只提示。
 *
 * shortcut: 预检固定探测 LEWORK_OPENCODE_BINARY 或 opencode；手工改 desktop.yaml 里的
 * agent.opencode.binary 只影响 sidecar 启动，等设置项落地后再让预检读文件。
 */
export async function probeOpenCode(
	binary: string,
	run: OpenCodeProbeRunner = runOpenCodeVersion,
): Promise<"missing" | "ok" | "warn"> {
	try {
		await run(binary);
		return "ok";
	} catch (error) {
		return (error as NodeJS.ErrnoException).code === "ENOENT" ? "missing" : "warn";
	}
}

/** LocalBackend 是已经可用（复用或新拉起）的本机后端；stop 只负责回收自己管理的进程。 */
export interface LocalBackend {
	baseURL: string;
	stop(): Promise<void>;
}

export interface SpawnOptions {
	windowsHide: boolean;
	stdio: ["ignore", number, number];
}

/** StartLocalBackendOptions 的每个能力都可注入，测试因此不需要真的监听端口或拉起进程。 */
export interface StartLocalBackendOptions {
	binary: string;
	userDataDir: string;
	spawnProcess?: (command: string, args: string[], options: SpawnOptions) => { pid?: number };
	isAlive?: (pid: number) => boolean;
	probeHealth?: (baseURL: string) => Promise<boolean>;
	killTree?: (pid: number) => Promise<void>;
	sleep?: (ms: number) => Promise<void>;
	healthTimeoutMs?: number;
	pollIntervalMs?: number;
	platform?: NodeJS.Platform;
}

const PID_FILE = "sidecar.pid";
const LOG_FILE = "lework-sidecar.log";

/** 只把可解析的正整数当作 PID；文件缺失或内容损坏都按“没有记录”处理。 */
export function readPidFile(path: string): number | null {
	try {
		const pid = Number.parseInt(readFileSync(path, "utf8").trim(), 10);
		return Number.isInteger(pid) && pid > 0 ? pid : null;
	} catch {
		return null;
	}
}

export function removeFile(path: string): void {
	rmSync(path, { force: true });
}

/** EPERM 说明进程存在只是无权发信号，因此只有 ESRCH 才算已退出。 */
export function defaultIsAlive(pid: number): boolean {
	try {
		process.kill(pid, 0);
		return true;
	} catch (error) {
		return (error as NodeJS.ErrnoException).code !== "ESRCH";
	}
}

function sendSignal(pid: number, signal: NodeJS.Signals): void {
	try {
		process.kill(pid, signal);
	} catch (error) {
		if ((error as NodeJS.ErrnoException).code !== "ESRCH") throw error;
	}
}

function taskkill(pid: number): Promise<void> {
	return new Promise((resolve) => {
		execFile("taskkill", ["/PID", String(pid), "/T", "/F"], () => resolve());
	});
}

/** 默认 killTree 先礼后兵：SIGTERM 等 5s，仍在就 SIGKILL；已经退出不算错误。 */
export function createKillTree(
	platform: NodeJS.Platform,
	isAlive: (pid: number) => boolean,
	sleep: (ms: number) => Promise<void>,
): (pid: number) => Promise<void> {
	return async (pid) => {
		if (platform === "win32") {
			await taskkill(pid);
			return;
		}
		sendSignal(pid, "SIGTERM");
		for (let waited = 0; waited < 5000 && isAlive(pid); waited += 200) {
			await sleep(200);
		}
		if (isAlive(pid)) sendSignal(pid, "SIGKILL");
	};
}

/** 健康检查只认 2xx/3xx；连接被拒、超时都当作“还没起来”。 */
async function defaultProbeHealth(baseURL: string): Promise<boolean> {
	try {
		const response = await fetch(`${baseURL}/healthz`, {
			signal: AbortSignal.timeout(1000),
		});
		return response.ok;
	} catch {
		return false;
	}
}

function defaultSleep(ms: number): Promise<void> {
	return new Promise((resolve) => setTimeout(resolve, ms));
}

/** 生产 spawn 必须自己消费 'error'：ENOENT/EACCES 是异步触发的，否则会冒泡成主进程未捕获异常。 */
export function defaultSpawn(
	command: string,
	args: string[],
	options: SpawnOptions,
	logPath: string,
) {
	const child = spawn(command, args, options);
	child.once("error", (error) => {
		try {
			appendFileSync(logPath, `\n[spawn] ${error.message}\n`);
		} catch {
			// 日志写不进去也不能让 spawn 错误逃逸成未捕获异常。
		}
	});
	return child;
}

/**
 * startLocalBackend 复用或拉起 userData 内受管的 sidecar。
 *
 * 只有 sidecar.pid 记录且进程存活、端口健康时才复用；端口被陌生人占用必须报错，
 * 因为杀掉不受管的进程属于用户数据风险。
 */
export async function startLocalBackend(options: StartLocalBackendOptions): Promise<LocalBackend> {
	const platform = options.platform ?? process.platform;
	const healthTimeoutMs = options.healthTimeoutMs ?? 10_000;
	const pollIntervalMs = Math.max(1, options.pollIntervalMs ?? 200);
	const pidPath = join(options.userDataDir, PID_FILE);
	const logPath = join(options.userDataDir, LOG_FILE);
	const spawnProcess = options.spawnProcess ?? ((c, a, o) => defaultSpawn(c, a, o, logPath));
	const isAlive = options.isAlive ?? defaultIsAlive;
	const probeHealth = options.probeHealth ?? defaultProbeHealth;
	const sleep = options.sleep ?? defaultSleep;
	const killTree = options.killTree ?? createKillTree(platform, isAlive, sleep);

	ensureDesktopConfigFile(options.userDataDir, {
		hostname: hostname(),
		homeDir: homedir(),
	});

	const stopRecorded = (pid: number): LocalBackend => {
		let stopped = false;
		return {
			baseURL: LOCAL_BACKEND_URL,
			stop: async () => {
				if (stopped) return;
				await killTree(pid);
				if (readPidFile(pidPath) === pid) removeFile(pidPath);
				stopped = true;
			},
		};
	};

	const recorded = readPidFile(pidPath);
	if (recorded !== null && isAlive(recorded)) {
		if (await probeHealth(LOCAL_BACKEND_URL)) return stopRecorded(recorded);
		await killTree(recorded);
		removeFile(pidPath);
	} else {
		removeFile(pidPath);
		if (await probeHealth(LOCAL_BACKEND_URL)) {
			throw new Error(`端口 ${LOCAL_BACKEND_PORT} 已被其他进程占用`);
		}
	}

	const logFd = openSync(logPath, "a", 0o600);
	let pid: number | undefined;
	try {
		const child = spawnProcess(
			options.binary,
			buildLocalBackendArgs({
				configPath: join(options.userDataDir, "desktop.yaml"),
				dbPath: join(options.userDataDir, "controlplane.db"),
			}),
			{ windowsHide: true, stdio: ["ignore", logFd, logFd] },
		);
		pid = child.pid;
	} finally {
		closeSync(logFd);
	}
	if (!pid) throw new Error(`无法拉起本机后端，详见 ${logPath}`);
	writeFileSync(pidPath, String(pid), { mode: 0o600 });

	for (let waited = 0; waited < healthTimeoutMs; waited += pollIntervalMs) {
		if (await probeHealth(LOCAL_BACKEND_URL)) return stopRecorded(pid);
		await sleep(pollIntervalMs);
	}

	await killTree(pid);
	removeFile(pidPath);
	throw new Error(`本机后端在 ${healthTimeoutMs}ms 内未就绪，详见 ${logPath}`);
}
