import { homedir, hostname } from "node:os";
import { join } from "node:path";
import { electronApp, is, optimizer } from "@electron-toolkit/utils";
import {
	app,
	BrowserWindow,
	dialog,
	ipcMain,
	Menu,
	nativeImage,
	session,
	shell,
	Tray,
} from "electron";
import {
	type DesktopPolicyDocument,
	desktopOpenExternalChannel,
	desktopOpenPolicyPdfChannel,
} from "../shared/auto-update";
import {
	type DesktopConfig,
	type DesktopMode,
	type DesktopModeState,
	desktopClearLocalNodeChannel,
	desktopGetLocalNodeChannel,
	desktopGetModeChannel,
	desktopGetServerAddressChannel,
	desktopJoinLocalNodeChannel,
	desktopLocalBackendAvailableChannel,
	desktopSetApiBaseURLChannel,
	desktopSetModeChannel,
	desktopStopLocalNodeChannel,
	desktopTestServerConnectionChannel,
	desktopUseLocalBackendChannel,
} from "../shared/desktop-config";
import { desktopPreviewLocalURLChannel } from "../shared/desktop-preview";
import {
	isAppQuitPrepared,
	isAppQuitting,
	markAppQuitting,
	prepareForAppQuit,
	prepareWindowForHide,
} from "./app-lifecycle";
import { getDesktopUpdateState, registerDesktopAutoUpdate } from "./auto-update";
import {
	isModeUnconfigured,
	migrateBackendMode,
	migrateControlPlaneBaseURL,
	readDesktopConfig,
	resolveBackendMode,
	toAPIBaseURL,
	toControlPlaneBaseURL,
	writeDesktopConfig,
} from "./desktop-config";
import { isProductionDevToolsShortcut } from "./devtools-shortcut";
import { shouldOpenExternalUrl } from "./external-navigation";
import {
	LOCAL_BACKEND_URL,
	type LocalBackend,
	localBackendBinary,
	probeOpenCode,
	startLocalBackend,
} from "./local-backend";
import { LOCAL_ORIGIN_PORT, type LocalOrigin, startLocalOrigin } from "./local-origin";
import {
	buildRestoreScript,
	parseLocalStorageSnapshot,
	runBestEffortMigration,
} from "./local-storage-migration";
import { createPreviewTunnelManager, type PreviewTunnelManager } from "./preview-tunnel";
import {
	getRemoteNodeState,
	joinRemoteNode,
	startExistingRemoteNode,
	stopRemoteNode,
	stopRemoteNodeProcess,
} from "./remote-node";
import { configureTrayInteractions } from "./tray-interactions";
import { resolveUpstreams } from "./upstreams";

const CONNECTION_TEST_TIMEOUT_MS = 8000;

let mainWindow: BrowserWindow | null = null;
let tray: Tray | null = null;
let mainWindowHideInProgress = false;
let localOrigin: LocalOrigin | null = null;
let previewTunnels: PreviewTunnelManager | null = null;
let localBackend: LocalBackend | null = null;
let localBackendStart: Promise<LocalBackend | null> | null = null;
let configDir = "";
// 旧 file:// origin 的 localStorage 快照：主窗口第一次加载后写回再刷新。
let pendingRestore: Record<string, string> | null = null;

// 中文注释：银河麒麟/UKUI 主要通过 X11 WM_CLASS 将运行窗口关联到 .desktop 启动器。
// 显式固定 class，避免不同 Electron/Chromium 版本使用产品名或可执行文件名导致匹配失败。
if (process.platform === "linux") {
	app.commandLine.appendSwitch("class", "lework-desktop");
}

const gotSingleInstanceLock = app.requestSingleInstanceLock();

if (!gotSingleInstanceLock) {
	markAppQuitting();
	app.quit();
}

function getPolicyPdfPath(document: DesktopPolicyDocument): string {
	const fileName = document === "terms" ? "terms-of-service.pdf" : "privacy-policy.pdf";
	if (app.isPackaged) {
		return join(process.resourcesPath, fileName);
	}

	return join(__dirname, "../../resources", fileName);
}

function createWindow(): void {
	if (mainWindow && !mainWindow.isDestroyed()) {
		showMainWindow();
		return;
	}

	mainWindow = new BrowserWindow({
		width: 1280,
		height: 800,
		minWidth: 900,
		minHeight: 600,
		show: false,
		autoHideMenuBar: true,
		// mac 沉浸式一体化标题栏：隐藏系统标题栏，红绿灯按钮内嵌到侧栏左上角。
		// trafficLightPosition 与侧栏品牌行 padding-top 配合，让红绿灯落在 Logo 行左侧空白区。
		...(process.platform === "darwin"
			? {
					titleBarStyle: "hiddenInset" as const,
					trafficLightPosition: { x: 16, y: 14 },
				}
			: {}),
		icon: join(
			__dirname,
			"../../resources",
			process.platform === "darwin" ? "icon-mac.png" : "icon.png",
		),
		webPreferences: {
			preload: join(__dirname, "../preload/index.js"),
			sandbox: false,
		},
	});

	mainWindow.on("ready-to-show", () => {
		// 有旧数据待恢复时先保持隐藏，恢复 + reload 完成后再显示，避免闪一下旧状态。
		if (pendingRestore) return;
		showMainWindow();
	});

	mainWindow.webContents.setWindowOpenHandler((details) => {
		shell.openExternal(details.url);
		return { action: "deny" };
	});

	mainWindow.webContents.on("will-navigate", (event, url) => {
		const devRendererUrl = is.dev ? process.env.ELECTRON_RENDERER_URL : undefined;
		if (!shouldOpenExternalUrl(url, devRendererUrl)) {
			return;
		}

		event.preventDefault();
		void shell.openExternal(url);
	});

	mainWindow.webContents.on("before-input-event", (event, input) => {
		if (!app.isPackaged || !isProductionDevToolsShortcut(input, process.platform)) return;

		event.preventDefault();
		openMainWindowDevTools();
	});

	mainWindow.on("close", (event) => {
		if (isAppQuitting()) return;

		event.preventDefault();
		void hideMainWindow();
	});

	mainWindow.on("closed", () => {
		mainWindow = null;
	});

	if (is.dev && process.env.ELECTRON_RENDERER_URL) {
		mainWindow.loadURL(process.env.ELECTRON_RENDERER_URL);
	} else if (localOrigin) {
		mainWindow.loadURL(localOrigin.origin);
	} else {
		mainWindow.loadFile(join(__dirname, "../renderer/index.html"));
	}

	if (pendingRestore) {
		const entries = pendingRestore;
		pendingRestore = null;
		const window = mainWindow;
		window.webContents.once("did-finish-load", () => {
			void window.webContents
				.executeJavaScript(buildRestoreScript(entries))
				.catch((error) => console.error("[desktop] 恢复旧 localStorage 失败", error))
				.finally(() => {
					window.webContents.once("did-finish-load", () => showMainWindow());
					window.webContents.reload();
				});
		});
	}
}

function openMainWindowDevTools(): void {
	if (mainWindow && !mainWindow.isDestroyed() && !mainWindow.webContents.isDevToolsOpened()) {
		mainWindow.webContents.openDevTools({ mode: "detach" });
	}
}

function showMainWindow(): void {
	if (!mainWindow || mainWindow.isDestroyed()) {
		createWindow();
		return;
	}

	if (mainWindow.isMinimized()) mainWindow.restore();
	mainWindow.show();
	mainWindow.focus();
}

function focusMainWindow(): void {
	showMainWindow();

	if (process.platform === "win32" && mainWindow && !mainWindow.isDestroyed()) {
		mainWindow.setAlwaysOnTop(true);
		mainWindow.setAlwaysOnTop(false);
	}
}

async function hideMainWindow(): Promise<void> {
	if (!mainWindow || mainWindow.isDestroyed()) return;
	if (mainWindowHideInProgress) return;

	mainWindowHideInProgress = true;
	const window = mainWindow;
	try {
		await prepareWindowForHide(window);
		if (!window.isDestroyed()) {
			window.hide();
		}
	} finally {
		mainWindowHideInProgress = false;
	}
}

function createTray(): void {
	if (tray) return;

	const trayIconFile = process.platform === "darwin" ? "tray-icon.png" : "icon.png";
	const icon = nativeImage.createFromPath(join(__dirname, "../../resources", trayIconFile));
	const trayIcon =
		process.platform === "darwin"
			? icon.resize({ width: 18, height: 18 })
			: icon.resize({ width: 20, height: 20 });

	tray = new Tray(trayIcon);
	tray.setToolTip("Lework");
	configureTrayInteractions(tray, process.platform, buildTrayMenu, showMainWindow);
}

function buildTrayMenu(): Menu {
	const updateState = getDesktopUpdateState();

	return Menu.buildFromTemplate([
		{
			label: "状态：运行中",
			enabled: false,
		},
		{
			label: `版本：${app.getVersion()}`,
			enabled: false,
		},
		{
			label: `发现新版本：${formatAvailableVersion(updateState.availableVersion || updateState.downloadedVersion)}`,
			enabled: false,
		},
		{ type: "separator" },
		{
			label: "打开 Lework",
			click: showMainWindow,
		},
		{ type: "separator" },
		{
			label: "退出",
			accelerator: process.platform === "darwin" ? "Command+Q" : "Ctrl+Q",
			click: quitApp,
		},
	]);
}

function formatAvailableVersion(version: string | undefined): string {
	if (!version) return "暂无";

	return `${version}（重启服务后生效）`;
}

async function quitApp(): Promise<void> {
	markAppQuitting();
	await prepareForAppQuit();
	if (configDir) await stopRemoteNodeProcess(configDir).catch(() => undefined);
	await shutdownLocalBackend();
	await shutdownLocalOrigin();
	app.quit();
}

function isHttpURL(value: string): boolean {
	try {
		const url = new URL(value);
		return url.protocol === "http:" || url.protocol === "https:";
	} catch {
		return false;
	}
}

function normalizeServerURL(value: string): string {
	return value.trim().replace(/\/+$/, "");
}

function ensureLocalBackendStarted(binary: string | null): Promise<LocalBackend | null> {
	if (localBackend) return Promise.resolve(localBackend);
	// 并发调用共享同一次启动，否则两个 sidecar 抢同一个 sidecar.pid。
	if (localBackendStart) return localBackendStart;
	if (!binary) return Promise.resolve(null);

	localBackendStart = (async () => {
		const probe = await probeOpenCode(
			process.env.LEWORK_OPENCODE_BINARY ?? process.env.LEWORK_OPENCODE_BIN ?? "opencode",
		);
		if (probe === "missing") {
			const { response } = await dialog.showMessageBox({
				type: "warning",
				title: "未检测到 OpenCode",
				message: "本机模式需要先安装 OpenCode。",
				detail:
					"请先安装 OpenCode：npm install -g @opencode/cli（https://opencode.ai）。" +
					"现在继续进入界面时，节点会在线但会话不可用。",
				buttons: ["继续", "退出"],
				defaultId: 0,
				cancelId: 1,
			});
			if (response === 1) {
				markAppQuitting();
				app.quit();
				return null;
			}
		} else if (probe === "warn") {
			console.warn("[desktop] OpenCode 版本探测失败，继续启动本机后端");
		}

		let backend: LocalBackend;
		try {
			backend = await startLocalBackend({ binary, userDataDir: configDir });
		} catch (error) {
			const message = error instanceof Error ? error.message : String(error);
			console.error("[desktop] 本机后端启动失败", error);
			dialog.showErrorBox(
				"本机后端启动失败",
				`${message}\n\n请查看日志：${join(configDir, "lework-sidecar.log")}`,
			);
			return null;
		}

		// 启动期间用户已退出：回收刚拉起的 sidecar，避免退出后留下孤儿进程。
		if (isAppQuitting()) {
			await backend.stop();
			return null;
		}
		localBackend = backend;
		return backend;
	})().finally(() => {
		localBackendStart = null;
	});
	return localBackendStart;
}

async function shutdownLocalBackend(): Promise<void> {
	// 启动还在飞行时先等它落定，再决定是否需要回收。
	const pending = localBackendStart;
	if (pending) {
		try {
			await pending;
		} catch {
			// 启动本身失败时没有可回收的后端。
		}
	}
	if (!localBackend) return;

	const backend = localBackend;
	localBackend = null;
	try {
		await backend.stop();
	} catch (error) {
		console.error("[desktop] 停止本机后端失败", error);
	}
}

/** currentLocalBinary 每次重新解析，安装包更新或用户删除二进制后无需重启主进程。 */
function currentLocalBinary(): string | null {
	return localBackendBinary({
		isPackaged: app.isPackaged,
		resourcesPath: process.resourcesPath,
		platform: process.platform,
		env: process.env,
	});
}

/** 开发模式不自动拉起 sidecar（设计 §7.1），因此本机入口只在打包后提供。 */
function localBackendAvailable(): boolean {
	return !is.dev && currentLocalBinary() !== null;
}

function desktopModeState(): DesktopModeState {
	const config = readDesktopConfig(configDir);
	const localAvailable = localBackendAvailable();
	if (isModeUnconfigured(config)) {
		return { mode: "unconfigured", localAvailable, platform: process.platform };
	}
	return {
		mode: resolveBackendMode(config, localAvailable),
		localAvailable,
		platform: process.platform,
	};
}

function unsupportedModeMessage(): string {
	return process.platform === "darwin"
		? "macOS 暂不支持单机模式，请使用连接服务器模式"
		: "本机后端不可用";
}

function remoteServerURLFromConfig(config: DesktopConfig): string {
	return resolveUpstreams({ ...config, backend: "remote" }, null, process.env).controlPlaneBaseURL;
}

/** 切换运行模式：停用另一模式进程、切换上游并保留各自数据。 */
async function switchDesktopMode(next: DesktopMode): Promise<void> {
	if (next === "local") {
		if (is.dev) throw new Error("开发模式不支持本机内置服务");
		const binary = currentLocalBinary();
		if (!binary) throw new Error(unsupportedModeMessage());
		// 只停远程本机节点进程，保留凭证，切回远程且同服务器时可恢复。
		await stopRemoteNodeProcess(configDir);
		const backend = await ensureLocalBackendStarted(binary);
		if (isAppQuitting()) throw new Error("应用正在退出");
		if (!backend) throw new Error("本机后端启动失败");
		writeDesktopConfig(configDir, { backend: "local" });
		localOrigin?.setUpstreams(
			resolveUpstreams(
				{ ...readDesktopConfig(configDir), backend: "local" },
				backend.baseURL,
				process.env,
			),
		);
		return;
	}

	await shutdownLocalBackend();
	writeDesktopConfig(configDir, { backend: "remote" });
	const config = readDesktopConfig(configDir);
	localOrigin?.setUpstreams(resolveUpstreams({ ...config, backend: "remote" }, null, process.env));
	const binary = currentLocalBinary();
	if (localBackendAvailable() && binary) {
		try {
			await startExistingRemoteNode({
				binary,
				userDataDir: configDir,
				controlPlaneBaseURL: remoteServerURLFromConfig(config),
				homeDir: homedir(),
			});
		} catch (error) {
			console.error("[desktop] 恢复远程本机节点失败", error);
		}
	}
}

/** previewCookieSources 合并渲染源、控制面与本地源的 Cookie 来源。 */
function previewCookieSources(): string[] {
	return [
		mainWindow?.webContents.getURL(),
		currentUpstreams().controlPlaneBaseURL,
		localOrigin?.origin,
	].filter((value): value is string => Boolean(value));
}

/** previewTunnelManager 惰性创建；上游地址每次点击时读取，切换服务器后仍然正确。 */
function previewTunnelManager(): PreviewTunnelManager {
	if (previewTunnels) return previewTunnels;
	previewTunnels = createPreviewTunnelManager({
		controlPlaneBaseURL: () => currentUpstreams().controlPlaneBaseURL,
		cookieSources: previewCookieSources,
		cookiesFor: async (urls) => {
			const ses = mainWindow?.webContents.session ?? session.defaultSession;
			const lists = await Promise.all(urls.map((url) => ses.cookies.get({ url }).catch(() => [])));
			return lists.flat();
		},
		openExternal: (url) => shell.openExternal(url),
		showError: (title, message) => dialog.showErrorBox(title, message),
	});
	return previewTunnels;
}

/** currentUpstreams 按当前配置与 sidecar 状态解析上游，避免各 IPC 各自拼优先级。 */
function currentUpstreams(): { apiBaseURL: string; controlPlaneBaseURL: string } {
	const config = readDesktopConfig(configDir);
	const mode = resolveBackendMode(config, localBackendAvailable());
	return resolveUpstreams({ ...config, backend: mode }, localBackend?.baseURL ?? null, process.env);
}

async function readOldLocalStorage(): Promise<Record<string, string>> {
	const window = new BrowserWindow({
		show: false,
		webPreferences: {
			preload: join(__dirname, "../preload/index.js"),
			sandbox: false,
		},
	});
	try {
		await window.loadFile(join(__dirname, "../renderer/index.html"));
		const raw = await window.webContents.executeJavaScript("JSON.stringify({ ...localStorage })");
		return parseLocalStorageSnapshot(typeof raw === "string" ? raw : "");
	} catch (error) {
		console.error("[desktop] 读取旧 localStorage 失败", error);
		return {};
	} finally {
		if (!window.isDestroyed()) window.destroy();
	}
}

async function migrateFromFileOrigin(): Promise<void> {
	const config = readDesktopConfig(configDir);
	if (config.migratedFromFileOrigin === true) return;

	const entries = await readOldLocalStorage();
	const storedServerURL = entries["lework-server-base-url"];
	if (storedServerURL && isHttpURL(storedServerURL)) {
		const apiBaseURL = toAPIBaseURL(storedServerURL);
		const controlPlaneBaseURL = toControlPlaneBaseURL(apiBaseURL);
		writeDesktopConfig(configDir, { apiBaseURL, controlPlaneBaseURL, backend: "remote" });
		// 旧地址属于远程：停掉刚按 local 拉起的 sidecar，避免配置与上游各说各话。
		await shutdownLocalBackend();
		localOrigin?.setUpstreams(currentUpstreams());
	}
	if (Object.keys(entries).length > 0) pendingRestore = entries;
	writeDesktopConfig(configDir, { migratedFromFileOrigin: true });
}

async function shutdownLocalOrigin(): Promise<void> {
	if (!localOrigin) return;
	const origin = localOrigin;
	localOrigin = null;
	await origin.close();
}

ipcMain.handle(desktopOpenPolicyPdfChannel, async (_event, document: DesktopPolicyDocument) => {
	const result = await shell.openPath(getPolicyPdfPath(document));
	return result === "";
});

ipcMain.handle(desktopOpenExternalChannel, async (_event, url: unknown) => {
	if (typeof url !== "string" || !shouldOpenExternalUrl(url)) {
		return false;
	}

	await shell.openExternal(url);
	return true;
});

ipcMain.handle(desktopPreviewLocalURLChannel, async (_event, nodeID: unknown, url: unknown) => {
	if (typeof nodeID !== "string" || typeof url !== "string") return false;
	return previewTunnelManager().preview(nodeID, url);
});

ipcMain.handle(desktopGetServerAddressChannel, () => currentUpstreams().controlPlaneBaseURL);

ipcMain.handle(desktopLocalBackendAvailableChannel, () => localBackendAvailable());

ipcMain.handle(desktopUseLocalBackendChannel, async () => {
	await switchDesktopMode("local");
});

ipcMain.handle(desktopGetModeChannel, () => desktopModeState());

ipcMain.handle(desktopSetModeChannel, async (_event, raw: unknown) => {
	if (raw !== "local" && raw !== "remote") throw new Error("无效的运行模式");
	await switchDesktopMode(raw);
});

ipcMain.handle(desktopGetLocalNodeChannel, () => {
	const mode = desktopModeState().mode;
	if (mode !== "remote") return { phase: "idle" as const };
	return getRemoteNodeState(configDir);
});

ipcMain.handle(desktopJoinLocalNodeChannel, async (_event, raw: unknown) => {
	if (typeof raw !== "string" || !raw.trim()) throw new Error("配对码不能为空");
	if (desktopModeState().mode !== "remote") {
		throw new Error("只有连接服务器模式才能加入本机节点");
	}
	const binary = currentLocalBinary();
	if (!localBackendAvailable() || !binary) {
		throw new Error(
			process.platform === "darwin" ? "macOS 暂不支持启动本机节点" : "当前构建未内置本机节点程序",
		);
	}
	return joinRemoteNode({
		binary,
		userDataDir: configDir,
		controlPlaneBaseURL: currentUpstreams().controlPlaneBaseURL,
		code: raw,
		nodeName: hostname(),
		homeDir: homedir(),
	});
});

ipcMain.handle(desktopStopLocalNodeChannel, async () => {
	if (desktopModeState().mode !== "remote") return {};
	return stopRemoteNode(configDir);
});

ipcMain.handle(desktopClearLocalNodeChannel, async () => {
	// 单机模式下保留远程节点身份，切换回远程且同服务器时仍可自动上线。
	if (desktopModeState().mode !== "remote") return;
	await stopRemoteNode(configDir);
});

ipcMain.handle(desktopSetApiBaseURLChannel, async (_event, raw: unknown) => {
	if (typeof raw !== "string") return;
	const trimmed = raw.trim();
	// 空输入只是回到当前配置，不把默认值写死进文件。
	if (!trimmed) {
		localOrigin?.setUpstreams(currentUpstreams());
		return;
	}
	// 渲染层只交一个地址；控制面基地址由它去掉 /v1 得到，保留部署路径。
	const apiBaseURL = toAPIBaseURL(trimmed);
	if (!isHttpURL(apiBaseURL)) {
		throw new Error("服务地址必须是 http(s) 地址");
	}
	const upstreams = {
		apiBaseURL,
		controlPlaneBaseURL: toControlPlaneBaseURL(apiBaseURL),
	};
	const previousServer = currentUpstreams().controlPlaneBaseURL;
	if (previousServer !== upstreams.controlPlaneBaseURL) {
		// 本机节点身份只属于当前服务器：换地址后停进程并清理本地凭证。
		await stopRemoteNode(configDir).catch((error) => {
			console.error("[desktop] 清理本机节点身份失败", error);
		});
	}
	// 切到远程必须落盘 backend，否则下次启动仍按 local 解析、新地址被忽略。
	writeDesktopConfig(configDir, { ...upstreams, backend: "remote" });
	localOrigin?.setUpstreams(upstreams);
	await shutdownLocalBackend();
});

ipcMain.handle(desktopTestServerConnectionChannel, async (_event, raw: unknown) => {
	if (typeof raw !== "string" || raw.trim() === "") {
		throw new Error("服务地址不能为空");
	}
	const baseURL = normalizeServerURL(raw);
	if (!isHttpURL(baseURL)) {
		throw new Error("服务地址必须是 http(s) 地址");
	}
	// /api/me 与控制面同前缀；用户输入的 /v1 只属于旧后端路径，不能带进探测。
	const probe = `${toControlPlaneBaseURL(toAPIBaseURL(baseURL))}/api/me`;

	const controller = new AbortController();
	const timeout = setTimeout(() => controller.abort(), CONNECTION_TEST_TIMEOUT_MS);
	try {
		const response = await fetch(probe, {
			headers: { Accept: "application/json" },
			signal: controller.signal,
		});
		// 401/403 只说明浏览器没有会话，控制面本身可达。
		if (!response.ok && response.status !== 401 && response.status !== 403) {
			throw new Error(`服务返回异常状态（HTTP ${response.status}）`);
		}
		return baseURL;
	} catch (error) {
		if (error instanceof Error && error.name === "AbortError") {
			throw new Error("连接超时，请检查服务地址和网络");
		}
		throw error;
	} finally {
		clearTimeout(timeout);
	}
});

app.whenReady().then(async () => {
	electronApp.setAppUserModelId("com.lework.desktop");

	app.on("browser-window-created", (_, window) => {
		optimizer.watchWindowShortcuts(window);
	});

	configDir = app.getPath("userData");

	const initialConfig = readDesktopConfig(configDir);
	const modeUnconfigured = isModeUnconfigured(initialConfig);
	if (!modeUnconfigured) {
		// 旧安装只存了 /v1 地址：先补齐控制面 origin，再启动本地源，否则 /api
		// 会继续反代到默认的 127.0.0.1:8787。
		const migration = migrateControlPlaneBaseURL(initialConfig);
		if (migration) writeDesktopConfig(configDir, migration);
	}

	// 开发模式默认不拉起 sidecar；本机模式只在打包且二进制存在时可用。
	const binary = currentLocalBinary();
	const localAvailable = !is.dev && binary !== null;
	if (!modeUnconfigured) {
		const migrated = migrateBackendMode(
			readDesktopConfig(configDir),
			localAvailable,
			Boolean(process.env.LEWORK_CONTROL_PLANE_URL),
		);
		if (migrated) writeDesktopConfig(configDir, migrated);
	}
	const mode = resolveBackendMode(readDesktopConfig(configDir), localAvailable);

	if (!is.dev && mode === "local") {
		await ensureLocalBackendStarted(binary);
		// OpenCode 弹窗选择「退出」时不再创建本地源、窗口和托盘。
		if (isAppQuitting()) return;
	}

	if (!is.dev && !modeUnconfigured && mode === "remote" && localAvailable && binary) {
		const config = readDesktopConfig(configDir);
		try {
			await startExistingRemoteNode({
				binary,
				userDataDir: configDir,
				controlPlaneBaseURL: remoteServerURLFromConfig(config),
				homeDir: homedir(),
			});
		} catch (error) {
			console.error("[desktop] 恢复远程本机节点失败", error);
		}
	}

	if (!is.dev) {
		// sidecar 起不来也要指向固定本地地址，让连接门禁提供改地址入口。
		const localURL = mode === "local" ? (localBackend?.baseURL ?? LOCAL_BACKEND_URL) : null;
		try {
			localOrigin = await startLocalOrigin({
				rootDir: join(__dirname, "../renderer"),
				...resolveUpstreams(
					{ ...readDesktopConfig(configDir), backend: mode },
					localURL,
					process.env,
				),
				port: LOCAL_ORIGIN_PORT,
			});
		} catch (error) {
			const message = error instanceof Error ? error.message : String(error);
			dialog.showErrorBox(
				"Lework 无法启动",
				`本地渲染源（127.0.0.1:${LOCAL_ORIGIN_PORT}）启动失败：${message}\n\n请关闭占用该端口的程序后重试。`,
			);
			markAppQuitting();
			app.quit();
			return;
		}
		if (!modeUnconfigured) await runBestEffortMigration(migrateFromFileOrigin);
	}

	createWindow();
	createTray();
	registerDesktopAutoUpdate();

	app.on("activate", () => {
		if (!mainWindow || mainWindow.isDestroyed()) {
			createWindow();
			return;
		}

		showMainWindow();
	});
});

app.on("second-instance", () => {
	focusMainWindow();
});

app.on("window-all-closed", () => {
	if (process.platform !== "darwin") app.quit();
});

app.on("before-quit", (event) => {
	markAppQuitting();

	if (isAppQuitPrepared()) {
		return;
	}

	event.preventDefault();
	void prepareForAppQuit()
		.then(async () => {
			if (configDir) await stopRemoteNodeProcess(configDir).catch(() => undefined);
			await shutdownLocalBackend();
			await shutdownLocalOrigin();
			await previewTunnels?.close();
		})
		.finally(() => {
			app.quit();
		});
});
