import { LOCAL_BACKEND_URL } from "./local-backend";

const DEFAULT_API_UPSTREAM = "http://localhost:8080/v1";
const DEFAULT_CONTROL_PLANE_URL = "http://127.0.0.1:8787";

/** UpstreamConfig 只描述上游解析需要的配置字段，避免依赖完整的 DesktopConfig。 */
export interface UpstreamConfig {
	backend?: "local" | "remote";
	apiBaseURL?: string;
	controlPlaneBaseURL?: string;
}

/**
 * resolveUpstreams 决定本地渲染源反代到哪个上游。
 *
 * 本机模式必须忽略 LEWORK_CONTROL_PLANE_URL，否则用户设过远程覆盖时本地源会
 * 把 /api 反代到远程，而 sidecar 却在本地空转；远程模式保留环境变量 > 保存地址 > 默认值。
 */
export function resolveUpstreams(
	config: UpstreamConfig,
	localBackendURL: string | null,
	env: Record<string, string | undefined> = process.env,
): { apiBaseURL: string; controlPlaneBaseURL: string } {
	const apiBaseURL = config.apiBaseURL ?? env.LEWORK_API_UPSTREAM ?? DEFAULT_API_UPSTREAM;
	if (config.backend === "local") {
		return { apiBaseURL, controlPlaneBaseURL: localBackendURL ?? LOCAL_BACKEND_URL };
	}
	return {
		apiBaseURL,
		controlPlaneBaseURL:
			env.LEWORK_CONTROL_PLANE_URL ?? config.controlPlaneBaseURL ?? DEFAULT_CONTROL_PLANE_URL,
	};
}
