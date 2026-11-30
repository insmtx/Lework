// @vitest-environment jsdom

import {
	normalizeAPIBaseURL,
	PRIVATE_DEPLOYMENT_MODE_STORAGE_KEY,
	readServerBaseURL,
	resolveIsPrivateDeployment,
	SERVER_CONFIG_STORAGE_KEY,
	saveServerBaseURL,
	testServerConnection,
} from "@lework/store";
import { afterEach, describe, expect, it, vi } from "vitest";

const LEGACY_PRIVATE_SERVER_CONFIG_STORAGE_KEY = "lework-private-server-base-url";

describe("private server config", () => {
	afterEach(() => {
		window.localStorage.removeItem(SERVER_CONFIG_STORAGE_KEY);
		window.localStorage.removeItem(LEGACY_PRIVATE_SERVER_CONFIG_STORAGE_KEY);
		window.localStorage.removeItem(PRIVATE_DEPLOYMENT_MODE_STORAGE_KEY);
		vi.unstubAllGlobals();
	});

	it("forces private deployment when the localStorage override key exists", () => {
		expect(resolveIsPrivateDeployment()).toBe(false);

		window.localStorage.setItem(PRIVATE_DEPLOYMENT_MODE_STORAGE_KEY, "1");
		expect(resolveIsPrivateDeployment()).toBe(true);
	});

	it("normalizes root and v1 service addresses", () => {
		expect(normalizeAPIBaseURL(" https://lework.example.com/ ")).toBe(
			"https://lework.example.com/v1",
		);
		expect(normalizeAPIBaseURL("http://localhost:8080/v1/")).toBe("http://localhost:8080/v1");
		expect(normalizeAPIBaseURL("https://host.example.com/api")).toBe(
			"https://host.example.com/api/v1",
		);
	});

	it("rejects unsafe or incomplete service addresses", () => {
		expect(() => normalizeAPIBaseURL("lework.example.com")).toThrow("完整的");
		expect(() => normalizeAPIBaseURL("file:///tmp/lework")).toThrow("仅支持");
		expect(() => normalizeAPIBaseURL("https://user:pass@example.com")).toThrow("用户名或密码");
		expect(() => normalizeAPIBaseURL("https://example.com?token=secret")).toThrow("查询参数");
	});

	it("persists the normalized service address", () => {
		saveServerBaseURL("https://lework.example.com");

		expect(window.localStorage.getItem(SERVER_CONFIG_STORAGE_KEY)).toBe(
			"https://lework.example.com/v1",
		);
		expect(readServerBaseURL()).toBe("https://lework.example.com/v1");
	});

	it("migrates the legacy private server address into the shared key", () => {
		window.localStorage.setItem(
			LEGACY_PRIVATE_SERVER_CONFIG_STORAGE_KEY,
			"https://legacy.example.com/v1",
		);

		expect(readServerBaseURL()).toBe("https://legacy.example.com/v1");
		expect(window.localStorage.getItem(SERVER_CONFIG_STORAGE_KEY)).toBe(
			"https://legacy.example.com/v1",
		);
		expect(window.localStorage.getItem(LEGACY_PRIVATE_SERVER_CONFIG_STORAGE_KEY)).toBeNull();
	});

	it("probes /api/me and treats 200/401/403 as reachable", async () => {
		const reachable = ["200", "401", "403"];
		for (const status of reachable) {
			const fetchMock = vi.fn().mockResolvedValue(new Response("{}", { status: Number(status) }));
			vi.stubGlobal("fetch", fetchMock);

			await expect(testServerConnection("https://lework.example.com")).resolves.toBe(
				"https://lework.example.com/v1",
			);
			expect(fetchMock.mock.calls[0]?.[0]).toBe("https://lework.example.com/api/me");
		}

		const fetchMock = vi.fn().mockResolvedValue(new Response("{}", { status: 500 }));
		vi.stubGlobal("fetch", fetchMock);
		await expect(testServerConnection("https://broken.example.com")).rejects.toThrow(
			"服务返回异常状态（HTTP 500）",
		);
	});
});
