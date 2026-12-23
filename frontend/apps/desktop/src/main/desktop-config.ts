import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { DesktopConfig } from "../shared/desktop-config";

const CONFIG_FILE = "desktop-config.json";

export function readDesktopConfig(dir: string): DesktopConfig {
	let raw: string;
	try {
		raw = readFileSync(join(dir, CONFIG_FILE), "utf8");
	} catch {
		return {};
	}

	let parsed: unknown;
	try {
		parsed = JSON.parse(raw);
	} catch {
		return {};
	}
	if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
		return {};
	}

	const record = parsed as Record<string, unknown>;
	const config: DesktopConfig = {};
	if (typeof record.apiBaseURL === "string") config.apiBaseURL = record.apiBaseURL;
	if (typeof record.controlPlaneBaseURL === "string") {
		config.controlPlaneBaseURL = record.controlPlaneBaseURL;
	}
	if (record.backend === "local" || record.backend === "remote") {
		config.backend = record.backend;
	}
	if (typeof record.migratedFromFileOrigin === "boolean") {
		config.migratedFromFileOrigin = record.migratedFromFileOrigin;
	}
	return config;
}

export function writeDesktopConfig(dir: string, patch: Partial<DesktopConfig>): DesktopConfig {
	const next = { ...readDesktopConfig(dir), ...patch };
	mkdirSync(dir, { recursive: true });
	writeFileSync(join(dir, CONFIG_FILE), `${JSON.stringify(next, null, 2)}\n`, "utf8");
	return next;
}

/** 全新安装（配置为空）才展示模式选择页；任何旧字段都按旧安装迁移。 */
export function isModeUnconfigured(config: DesktopConfig): boolean {
	return !config.backend && Object.keys(config).length === 0;
}

/** toAPIBaseURL 把用户输入的服务根地址补成 /v1；已有 /v1 时保持原样，重复调用不变。 */
export function toAPIBaseURL(value: string): string {
	const trimmed = value.trim().replace(/\/+$/, "");
	return trimmed.endsWith("/v1") ? trimmed : `${trimmed}/v1`;
}

/**
 * toControlPlaneBaseURL 从 /v1 地址得到控制面基地址：只去掉末尾 /v1，保留部署路径。
 *
 * 反代按同一个前缀转发 /api 与 /v1，所以 https://host/lework/v1 的控制面是
 * https://host/lework，不能退化成 origin。
 */
export function toControlPlaneBaseURL(apiBaseURL: string): string {
	return apiBaseURL.trim().replace(/\/+$/, "").replace(/\/v1$/, "");
}

/**
 * migrateControlPlaneBaseURL 从旧的 /v1 地址推导控制面基地址。
 *
 * 单地址改造前旧安装只存了 apiBaseURL；不补 controlPlaneBaseURL 的话本地源会
 * 继续把 /api 反代到默认的 127.0.0.1:8787，等于没迁移。已有值或地址不可解析时
 * 返回 null，调用方无需写入。
 */
export function migrateControlPlaneBaseURL(config: DesktopConfig): Partial<DesktopConfig> | null {
	if (!config.apiBaseURL || config.controlPlaneBaseURL) return null;

	let url: URL;
	try {
		url = new URL(config.apiBaseURL);
	} catch {
		return null;
	}
	if (url.protocol !== "http:" && url.protocol !== "https:") return null;
	return { controlPlaneBaseURL: toControlPlaneBaseURL(config.apiBaseURL) };
}

/**
 * migrateBackendMode 给旧安装补上 backend 字段；已经显式配置过则返回 null。
 *
 * 旧安装只要存过任一远程地址就仍是远程；首次安装则在 sidecar 存在时默认本机，
 * 这样新用户不用先配服务器。环境变量覆盖（LEWORK_CONTROL_PLANE_URL）也按远程处理。
 */
export function migrateBackendMode(
	config: DesktopConfig,
	localAvailable: boolean,
	hasRemoteOverride = false,
): Partial<DesktopConfig> | null {
	if (config.backend) return null;
	if (config.apiBaseURL || config.controlPlaneBaseURL || hasRemoteOverride) {
		return { backend: "remote" };
	}
	return { backend: localAvailable ? "local" : "remote" };
}

/**
 * resolveBackendMode 决定实际使用的后端；配置为本机但 sidecar 不可用时退回远程。
 *
 * 只影响本次运行，不回写配置，否则临时缺失的 sidecar 会永久改掉用户的选择。
 */
export function resolveBackendMode(
	config: DesktopConfig,
	localAvailable: boolean,
): "local" | "remote" {
	return config.backend === "local" && localAvailable ? "local" : "remote";
}
