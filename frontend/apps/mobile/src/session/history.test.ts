import type { Message } from "@lework/api";
import { describe, expect, it } from "vitest";

import {
	createSessionHistoryCache,
	hasTailOverlap,
	mergeTail,
	nextAfterTail,
	prependOlder,
} from "./history";

function message(id: string, text: string): Message {
	return { id, role: "assistant", text };
}

describe("session history", () => {
	it("mergeTail 原地更新同 ID、追加新 ID 且保留已有顺序", () => {
		const current = [message("m1", "old"), message("m2", "keep")];
		const merged = mergeTail(current, [message("m2", "updated"), message("m3", "new")]);
		expect(merged.map((item) => item.id)).toEqual(["m1", "m2", "m3"]);
		expect(merged[1]?.text).toBe("updated");
	});

	it("prependOlder 去重且旧页在前", () => {
		const merged = prependOlder(
			[message("m2", "current"), message("m3", "current")],
			[message("m1", "older"), message("m2", "stale")],
		);
		expect(merged.map((item) => item.id)).toEqual(["m1", "m2", "m3"]);
		expect(merged[1]?.text).toBe("current");
	});

	it("nextAfterTail 只补全未知游标", () => {
		expect(nextAfterTail(undefined, "older")).toBe("older");
		expect(nextAfterTail("cursor", "older")).toBe("cursor");
		expect(nextAfterTail(null, "older")).toBeNull();
	});

	it("hasTailOverlap 判断尾页连续性与空集合", () => {
		expect(hasTailOverlap([], [message("a", "")])).toBe(true);
		expect(hasTailOverlap([message("a", "")], [])).toBe(true);
		expect(hasTailOverlap([message("a", "")], [message("b", "")])).toBe(false);
		expect(hasTailOverlap([message("a", "")], [message("a", "")])).toBe(true);
	});

	it("缓存按 LRU 淘汰并支持刷新、删除与清空", () => {
		const cache = createSessionHistoryCache(20);
		for (let index = 0; index < 20; index++) {
			cache.set(`k${index}`, { messages: [], next: undefined });
		}
		// 命中 k0 后它变成最新，淘汰的应是 k1。
		expect(cache.get("k0")).toBeDefined();
		cache.set("k20", { messages: [], next: undefined });
		expect(cache.get("k1")).toBeUndefined();
		expect(cache.get("k0")).toBeDefined();

		cache.delete("k0");
		expect(cache.get("k0")).toBeUndefined();

		cache.clear();
		expect(cache.get("k20")).toBeUndefined();
		expect(cache.get("k2")).toBeUndefined();
	});
});
