/**
 * DesktopConfig 是主进程持有的桌面本地配置。
 *
 * 上游地址必须在创建窗口之前就确定（本地源要按它反代 /api 与 /v1），所以
 * 这份配置落在主进程的 userData 目录，而不是渲染进程的 localStorage。
 */
export interface DesktopConfig {
	apiBaseURL?: string;
	controlPlaneBaseURL?: string;
	/** 使用本机 sidecar 还是远程控制面；缺省表示尚未迁移。 */
	backend?: "local" | "remote";
	/** 旧 file:// origin 的 localStorage 是否已经迁移过。 */
	migratedFromFileOrigin?: boolean;
}

export const desktopGetServerAddressChannel = "lework-desktop:get-server-address";
export const desktopSetApiBaseURLChannel = "lework-desktop:set-api-base-url";
export const desktopTestServerConnectionChannel = "lework-desktop:test-server-connection";
export const desktopLocalBackendAvailableChannel = "lework-desktop:local-backend-available";
export const desktopUseLocalBackendChannel = "lework-desktop:use-local-backend";

/** DesktopConfigApi 是渲染层可用的本地源配置能力。 */
export interface DesktopConfigApi {
	getServerAddress(): Promise<string>;
	setApiBaseURL(url: string): Promise<void>;
	testServerConnection(url: string): Promise<string>;
	isLocalBackendAvailable(): Promise<boolean>;
	useLocalBackend(): Promise<void>;
}
