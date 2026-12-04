// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	chooseAPIBaseURL,
	clearServerBaseURL,
	readServerBaseURL,
	SERVER_CONFIG_STORAGE_KEY,
	testServerConnection,
} from "./config";

const STORAGE_KEY = "lework-server-base-url";

beforeEach(() => {
	window.localStorage.clear();
});

afterEach(() => {
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
	delete (window as { leworkDesktop?: unknown }).leworkDesktop;
});

describe("chooseAPIBaseURL", () => {
	it("prefers a relative build-time base URL over a stored absolute address", () => {
		expect(
			chooseAPIBaseURL({
				isServer: false,
				buildURL: "/v1",
				storedURL: "https://private.example.com/v1",
			}),
		).toBe("/v1");
	});

	it("keeps the stored absolute address when the build URL is absolute", () => {
		expect(
			chooseAPIBaseURL({
				isServer: false,
				buildURL: "https://build.example.com/v1",
				storedURL: "https://private.example.com/v1",
			}),
		).toBe("https://private.example.com/v1");
	});

	it("falls back to the build URL when nothing is stored", () => {
		expect(
			chooseAPIBaseURL({
				isServer: false,
				buildURL: "https://build.example.com/v1",
				storedURL: null,
			}),
		).toBe("https://build.example.com/v1");
	});
});

describe("desktop bridge", () => {
	it("hands the normalized address to the desktop bridge on save", async () => {
		const setApiBaseURL = vi.fn().mockResolvedValue(undefined);
		Object.defineProperty(window, "leworkDesktop", {
			value: { setApiBaseURL, testServerConnection: vi.fn() },
			configurable: true,
		});
		const { saveServerBaseURL } = await import("./config");

		const saved = saveServerBaseURL("https://private.example.com");

		expect(saved).toBe("https://private.example.com/v1");
		expect(window.localStorage.getItem(STORAGE_KEY)).toBe("https://private.example.com/v1");
		expect(setApiBaseURL).toHaveBeenCalledWith("https://private.example.com/v1");
	});
});

describe("clearServerBaseURL", () => {
	it("removes both the current and legacy stored addresses", () => {
		window.localStorage.setItem(SERVER_CONFIG_STORAGE_KEY, "https://private.example.com/v1");
		window.localStorage.setItem("lework-private-server-base-url", "https://legacy.example.com/v1");

		clearServerBaseURL();

		expect(window.localStorage.getItem(SERVER_CONFIG_STORAGE_KEY)).toBeNull();
		expect(window.localStorage.getItem("lework-private-server-base-url")).toBeNull();
		expect(readServerBaseURL()).toBeNull();
	});
});

describe("testServerConnection", () => {
	it("treats 401 on /api/me as a reachable control plane", async () => {
		const fetchMock = vi.fn().mockResolvedValue(new Response("{}", { status: 401 }));
		vi.stubGlobal("fetch", fetchMock);

		await expect(testServerConnection("https://lework.example.com")).resolves.toBe(
			"https://lework.example.com/v1",
		);
		expect(fetchMock.mock.calls[0]?.[0]).toBe("https://lework.example.com/api/me");
	});

	it("keeps the deployment path in the /api/me probe", async () => {
		const fetchMock = vi.fn().mockResolvedValue(new Response("{}", { status: 401 }));
		vi.stubGlobal("fetch", fetchMock);

		await expect(testServerConnection("https://host.example.com/lework")).resolves.toBe(
			"https://host.example.com/lework/v1",
		);
		expect(fetchMock.mock.calls[0]?.[0]).toBe("https://host.example.com/lework/api/me");
	});
});
