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

	it("重启后首次就离线时从落盘 meta 恢复数据截止时间", async () => {
		const store = createMemoryStore();
		await createCachedApiClient(fakeClient(), store, ns).listNodes();

		// 新客户端模拟重启：内存里没有 lastSyncedAt，只能从存储里读。
		const base = fakeClient();
		const client = createCachedApiClient(base, store, ns);
		(base.listNodes as ReturnType<typeof vi.fn>).mockRejectedValue(
			new TypeError("Failed to fetch"),
		);

		await client.listNodes();
		// markOffline 异步补读 meta，等它落地。
		for (let i = 0; i < 10; i += 1) await Promise.resolve();

		expect(client.cache.getStatus().offline).toBe(true);
		expect(client.cache.getStatus().lastSyncedAt).not.toBeNull();
	});

	it("带游标的更早一页不会挤掉最新的 500 条", async () => {
		const store = createMemoryStore();
		const newest = Array.from({ length: 500 }, (_, i) => ({ id: String(i), role: "user" }));
		await store.set("test-ns:messages:n1:s1", { messages: newest });
		const older = Array.from({ length: 100 }, (_, i) => ({ id: String(-100 + i), role: "user" }));
		const base = fakeClient({ listMessages: vi.fn().mockResolvedValue({ messages: older }) });
		const client = createCachedApiClient(base, store, ns);

		await client.listMessages("n1", "s1", "cursor");

		const cached = await store.get<{ messages: { id: string }[] }>("test-ns:messages:n1:s1");
		expect(cached?.messages).toHaveLength(500);
		expect(cached?.messages.at(-1)?.id).toBe("499");
	});

	it("无 cursor 刷新保留已有 next 游标并合并更新消息", async () => {
		const store = createMemoryStore();
		const listMessages = vi
			.fn()
			.mockResolvedValueOnce({
				messages: [{ id: "1", role: "user", text: "a" }],
				next: "older-1",
			})
			.mockResolvedValueOnce({
				messages: [
					{ id: "1", role: "user", text: "a2" },
					{ id: "2", role: "assistant", text: "b" },
				],
				next: "older-new",
			});
		const client = createCachedApiClient(fakeClient({ listMessages }), store, ns);

		await client.listMessages("n1", "s1");
		await client.listMessages("n1", "s1");

		const cached = await client.cache.readMessages("n1", "s1");
		expect(cached?.messages.map((m) => m.id)).toEqual(["1", "2"]);
		expect(cached?.messages[0]?.text).toBe("a2");
		expect(cached?.next).toBe("older-1");
	});

	it("readMessages 读取已存页，未存返回 null；replaceMessages 覆盖旧页", async () => {
		const store = createMemoryStore();
		const listMessages = vi.fn().mockResolvedValue({
			messages: [
				{ id: "1", role: "user" },
				{ id: "2", role: "assistant" },
			],
			next: "older-1",
		});
		const client = createCachedApiClient(fakeClient({ listMessages }), store, ns);

		expect(await client.cache.readMessages("n1", "s1")).toBeNull();

		await client.listMessages("n1", "s1");
		expect(await client.cache.readMessages("n1", "s1")).toMatchObject({
			next: "older-1",
		});

		await client.cache.replaceMessages("n1", "s1", {
			messages: [{ id: "9", role: "user" }],
			next: null,
		});
		const replaced = await client.cache.readMessages("n1", "s1");
		expect(replaced?.messages.map((m) => m.id)).toEqual(["9"]);
		expect(replaced?.next).toBeNull();
	});

	it("缓存截断后游标未知", async () => {
		const store = createMemoryStore();
		const newest = Array.from({ length: 500 }, (_, i) => ({ id: String(i), role: "user" }));
		await store.set("test-ns:messages:n1:s1", { messages: newest, next: "older-1" });
		const older = Array.from({ length: 100 }, (_, i) => ({ id: String(-100 + i), role: "user" }));
		const base = fakeClient({
			listMessages: vi.fn().mockResolvedValue({ messages: older, next: "older-2" }),
		});
		const client = createCachedApiClient(base, store, ns);

		await client.listMessages("n1", "s1", "older-1");

		const cached = await client.cache.readMessages("n1", "s1");
		expect(cached?.messages).toHaveLength(500);
		expect(cached?.next).toBeUndefined();
	});
});
