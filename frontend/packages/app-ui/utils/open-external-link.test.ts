import { afterEach, describe, expect, it, vi } from "vitest";
import {
	desktopLocalPreview,
	isExternalHttpLink,
	isLocalPreviewLink,
	openExternalLink,
} from "./open-external-link";

describe("openExternalLink", () => {
	afterEach(() => {
		vi.restoreAllMocks();
		delete (window as Window & { leworkDesktop?: unknown }).leworkDesktop;
	});

	it("识别 Markdown 外链", () => {
		expect(isExternalHttpLink("https://example.com")).toBe(true);
		expect(isExternalHttpLink("/workbench")).toBe(false);
		expect(isExternalHttpLink(undefined)).toBe(false);
	});

	it("桌面端通过 leworkDesktop.openExternal 打开链接", () => {
		const openExternal = vi.fn().mockResolvedValue(true);
		(window as Window & { leworkDesktop?: { openExternal: typeof openExternal } }).leworkDesktop = {
			openExternal,
		};

		openExternalLink("https://example.com/docs");

		expect(openExternal).toHaveBeenCalledWith("https://example.com/docs");
	});

	it("Web 端使用 window.open 打开链接", () => {
		const windowOpen = vi.spyOn(window, "open").mockImplementation(() => null);

		openExternalLink("https://example.com/docs");

		expect(windowOpen).toHaveBeenCalledWith(
			"https://example.com/docs",
			"_blank",
			"noopener,noreferrer",
		);
	});
});

describe("local preview links", () => {
	it("只匹配 http 回环且带端口的链接", () => {
		expect(isLocalPreviewLink("http://localhost:5173")).toBe(true);
		expect(isLocalPreviewLink("http://127.0.0.1:8080/app")).toBe(true);
		expect(isLocalPreviewLink("http://[::1]:3000")).toBe(true);
		expect(isLocalPreviewLink("https://localhost:5173")).toBe(false);
		expect(isLocalPreviewLink("http://example.com:5173")).toBe(false);
		expect(isLocalPreviewLink("http://localhost")).toBe(false);
		expect(isLocalPreviewLink(undefined)).toBe(false);
	});

	afterEach(() => {
		delete (window as Window & { leworkDesktop?: unknown }).leworkDesktop;
	});

	it("没有桌面桥时返回 undefined", () => {
		expect(desktopLocalPreview("node-1")).toBeUndefined();
	});

	it("有桌面桥时把节点与 URL 一起传过去", () => {
		const previewLocalURL = vi.fn().mockResolvedValue(true);
		(
			window as Window & { leworkDesktop?: { previewLocalURL: typeof previewLocalURL } }
		).leworkDesktop = { previewLocalURL };

		desktopLocalPreview("node-1")?.("http://localhost:5173");

		expect(previewLocalURL).toHaveBeenCalledWith("node-1", "http://localhost:5173");
	});
});
