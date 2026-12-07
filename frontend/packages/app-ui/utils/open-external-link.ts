type DesktopExternalLinkApi = {
	openExternal?: (url: string) => Promise<boolean>;
	previewLocalURL?: (nodeID: string, url: string) => Promise<boolean>;
};

// 只匹配 http + 回环 + 显式端口，与桌面主进程的校验保持同一规则。
const LOOPBACK_HOSTS = new Set(["localhost", "127.0.0.1", "[::1]", "::1"]);

export function isLocalPreviewLink(href: string | undefined): href is string {
	if (typeof href !== "string" || !href.startsWith("http://")) {
		return false;
	}
	try {
		const url = new URL(href);
		return LOOPBACK_HOSTS.has(url.hostname) && url.port !== "";
	} catch {
		return false;
	}
}

/**
 * desktopLocalPreview 返回桌面桥的预览入口；网页与移动端没有桥时返回
 * undefined，渲染层行为保持不变。
 */
export function desktopLocalPreview(nodeID: string): ((url: string) => void) | undefined {
	if (typeof window === "undefined") {
		return undefined;
	}
	const preview = (window as Window & { leworkDesktop?: DesktopExternalLinkApi }).leworkDesktop
		?.previewLocalURL;
	if (!preview) {
		return undefined;
	}
	return (url) => void preview(nodeID, url);
}

export function isExternalHttpLink(href: string | undefined): href is string {
	return typeof href === "string" && (href.startsWith("http://") || href.startsWith("https://"));
}

function getDesktopExternalLinkApi(): DesktopExternalLinkApi | null {
	if (typeof window === "undefined") {
		return null;
	}

	return (window as Window & { leworkDesktop?: DesktopExternalLinkApi }).leworkDesktop ?? null;
}

export function openExternalLink(href: string): void {
	const desktopApi = getDesktopExternalLinkApi();
	if (desktopApi?.openExternal) {
		void desktopApi.openExternal(href);
		return;
	}

	window.open(href, "_blank", "noopener,noreferrer");
}
