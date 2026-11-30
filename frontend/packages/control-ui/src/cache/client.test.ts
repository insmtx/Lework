import { type ApiClient, ApiError } from "@lework/api";
import { describe, expect, it, vi } from "vitest";
import { createCachedApiClient } from "./client";
import { createMemoryStore } from "./kv";

const ns = async () => "test-ns";

function fakeClient(overrides: Partial<ApiClient> = {}): ApiClient {
	return {
		me: vi.fn().mockResolvedValue({
			kind: "user",
			role: "admin",
			user: { id: "u1", email: "a@b.c" },
		}),
		listNodes: vi.fn().mockResolvedValue([{ id: "n1" }]),
		listMessages: vi.fn().mockResolvedValue({ messages: [] }),
		sendPrompt: vi.fn().mockResolvedValue("msg-1"),
		logout: vi.fn().mockResolvedValue(null),
		...overrides,
	} as unknown as ApiClient;
}

describe("createCachedApiClient", () => {
	it("读取成功写缓存，无响应失败时回退", async () => {
		const base = fakeClient();
		const client = createCachedApiClient(base, createMemoryStore(), ns);

		expect(await client.listNodes()).toEqual([{ id: "n1" }]);
		(base.listNodes as ReturnType<typeof vi.fn>).mockRejectedValue(
			new TypeError("Failed to fetch"),
		);

		expect(await client.listNodes()).toEqual([{ id: "n1" }]);
		expect(client.cache.getStatus().offline).toBe(true);
	});

	it("HTTP 错误不回退缓存", async () => {
		const base = fakeClient();
		const client = createCachedApiClient(base, createMemoryStore(), ns);
		await client.listNodes();
		(base.listNodes as ReturnType<typeof vi.fn>).mockRejectedValue(new ApiError(500, "x", "boom"));

		await expect(client.listNodes()).rejects.toThrow("boom");
		expect(client.cache.getStatus().offline).toBe(false);
	});

	it("401 清空当前命名空间", async () => {
		const store = createMemoryStore();
		const base = fakeClient();
		const client = createCachedApiClient(base, store, ns);
		await client.listNodes();
		(base.listNodes as ReturnType<typeof vi.fn>).mockRejectedValue(
			new ApiError(401, "unauthorized", "过期"),
		);

		await expect(client.listNodes()).rejects.toThrow("过期");
		expect(await store.keys("test-ns:")).toEqual([]);
		expect(await client.cache.hasCache()).toBe(false);
	});

	it("换账号登录后清空缓存", async () => {
		const store = createMemoryStore();
		const base = fakeClient();
		const client = createCachedApiClient(base, store, ns);
		await client.me();
		await client.listNodes();

		(base.me as ReturnType<typeof vi.fn>).mockResolvedValue({
			kind: "user",
			role: "admin",
			user: { id: "u2", email: "x@y.z" },
		});
		await client.me();
		const keys = await store.keys("test-ns:");
		expect(keys).not.toContain("test-ns:nodes");
	});

	it("离线写操作直接拒绝并提示中文", async () => {
		const base = fakeClient();
		const client = createCachedApiClient(base, createMemoryStore(), ns);
		(base.listNodes as ReturnType<typeof vi.fn>).mockRejectedValue(
			new TypeError("Failed to fetch"),
		);
		await expect(client.listNodes()).rejects.toThrow();
		expect(client.cache.getStatus().offline).toBe(true);

		await expect(client.sendPrompt("n1", "s1", "hi", "k1")).rejects.toThrow(
			"当前离线，无法执行该操作",
		);
		expect(base.sendPrompt).not.toHaveBeenCalled();
	});

	it("写操作网络失败置离线并翻译错误", async () => {
		const base = fakeClient();
		const client = createCachedApiClient(base, createMemoryStore(), ns);
		(base.sendPrompt as ReturnType<typeof vi.fn>).mockRejectedValue(
			new TypeError("Failed to fetch"),
		);

		await expect(client.sendPrompt("n1", "s1", "hi", "k1")).rejects.toThrow("当前网络不可用");
		expect(client.cache.getStatus().offline).toBe(true);
	});

	it("hasCache 需要 authenticatedAt 与数据", async () => {
		const client = createCachedApiClient(fakeClient(), createMemoryStore(), ns);
		expect(await client.cache.hasCache()).toBe(false);
		await client.me();
		expect(await client.cache.hasCache()).toBe(false);
		await client.listNodes();
		expect(await client.cache.hasCache()).toBe(true);
	});

	it("超过 30 天未同步时清空缓存", async () => {
		const store = createMemoryStore();
		const client = createCachedApiClient(fakeClient(), store, ns);
		await client.me();
		await client.listNodes();
		const meta = await store.get<{ lastSyncedAt: number }>("test-ns:meta");
		await store.set("test-ns:meta", { ...meta, lastSyncedAt: Date.now() - 31 * 24 * 3600 * 1000 });

		await client.cache.pruneStale(30 * 24 * 3600 * 1000);
		expect(await store.keys("test-ns:")).toEqual([]);
	});

	it("logout 清空缓存", async () => {
		const store = createMemoryStore();
		const client = createCachedApiClient(fakeClient(), store, ns);
		await client.listNodes();
		await client.logout();
		expect(await store.keys("test-ns:")).toEqual([]);
	});
});
