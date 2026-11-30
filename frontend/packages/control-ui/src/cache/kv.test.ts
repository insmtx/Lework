// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { createCacheStore, createMemoryStore } from "./kv";

describe("内存键值存储", () => {
	it("读写删", async () => {
		const store = createMemoryStore();
		await store.set("a", { n: 1 });
		expect(await store.get<{ n: number }>("a")).toEqual({ n: 1 });
		await store.delete("a");
		expect(await store.get("a")).toBeNull();
	});

	it("按前缀列 key 与删除", async () => {
		const store = createMemoryStore();
		await store.set("ns:nodes", []);
		await store.set("ns:meta", {});
		await store.set("other:meta", {});
		expect((await store.keys("ns:")).sort()).toEqual(["ns:meta", "ns:nodes"]);
		await store.deletePrefix("ns:");
		expect(await store.keys("ns:")).toEqual([]);
		expect(await store.get("other:meta")).toEqual({});
	});
});

describe("createCacheStore", () => {
	it("jsdom 没有 IndexedDB 时退化为内存实现", async () => {
		const store = createCacheStore();
		await store.set("k", 1);
		expect(await store.get("k")).toBe(1);
	});
});
