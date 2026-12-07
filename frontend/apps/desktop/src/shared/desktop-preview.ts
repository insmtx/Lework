export const desktopPreviewLocalURLChannel = "lework-desktop:preview-local-url";

export type DesktopPreviewApi = {
	/**
	 * previewLocalURL 让桌面主进程在原始 localhost 端口上开隧道并打开原 URL。
	 * 返回 false 表示 URL 不适用（非 http 回环），调用方应回退默认外链行为。
	 */
	previewLocalURL: (nodeID: string, url: string) => Promise<boolean>;
};
