import type { Message } from "@lework/api";
import { describe, expect, it } from "vitest";
import { hasTailOverlap, mergeTail, nextAfterTail, prependOlder } from "./message-history";

const msg = (id: string, text: string): Message => ({ id, role: "user", text });

describe("message-history", () => {
	it("mergeTail 原地更新同 ID 并追加新 ID，保持已有顺序", () => {
		const result = mergeTail([msg("1", "a"), msg("2", "b")], [msg("2", "b2"), msg("3", "c")]);
		expect(result.map((m) => m.id)).toEqual(["1", "2", "3"]);
		expect(result[1]?.text).toBe("b2");
	});

	it("prependOlder 去重且旧页在前", () => {
		const result = prependOlder(
			[msg("2", "b"), msg("3", "c")],
			[msg("1", "a"), msg("1", "a-dup"), msg("2", "b")],
		);
		expect(result.map((m) => m.id)).toEqual(["1", "2", "3"]);
	});

	it("nextAfterTail 只在游标未初始化时采纳 pageNext", () => {
		expect(nextAfterTail(undefined, "older")).toBe("older");
		expect(nextAfterTail("cursor-1", "older")).toBe("cursor-1");
		expect(nextAfterTail(null, "older")).toBeNull();
		expect(nextAfterTail(undefined, undefined)).toBeNull();
	});

	it("hasTailOverlap 空集合视为连续，否则要求有相同 ID", () => {
		expect(hasTailOverlap([], [msg("1", "a")])).toBe(true);
		expect(hasTailOverlap([msg("1", "a")], [])).toBe(true);
		expect(hasTailOverlap([msg("1", "a")], [msg("2", "b")])).toBe(false);
		expect(hasTailOverlap([msg("1", "a")], [msg("1", "a")])).toBe(true);
	});
});
