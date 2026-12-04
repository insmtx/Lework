import { execFile } from "node:child_process";
import { existsSync, mkdirSync, writeFileSync } from "node:fs";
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
