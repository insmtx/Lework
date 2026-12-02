// @vitest-environment jsdom
import { advance, isUnread, READ_KEY, watermarkKey } from "@lework/api";
import { afterEach, describe, expect, it } from "vitest";
import { markRead, readWatermarks, writeWatermarks } from "./read-state";

afterEach(() => window.localStorage.clear());

describe("read watermark storage", () => {
	it("写入后能读回，并丢掉损坏值", () => {
		writeWatermarks({ "n1:s1": 100 });
		expect(readWatermarks()).toEqual({ "n1:s1": 100 });

		window.localStorage.setItem(READ_KEY, "{oops");
		expect(readWatermarks()).toEqual({});
	});

	it("markRead 只前进并落盘", () => {
		const first = markRead({}, "n1", "s1", 200);
		expect(first).toEqual({ [watermarkKey("n1", "s1")]: 200 });

		const older = markRead(first, "n1", "s1", 100);
		expect(older).toBe(first);
		expect(readWatermarks()).toEqual({ "n1:s1": 200 });

		const newer = markRead(first, "n1", "s1", 300);
		expect(newer).toEqual({ "n1:s1": 300 });
	});

	it("配合 isUnread 判断新内容", () => {
		const watermarks = advance({}, watermarkKey("n1", "s1"), Date.parse("2026-11-15T10:00:00Z"));
		expect(isUnread("2026-11-15T10:02:00Z", watermarks["n1:s1"], 0)).toBe(true);
		expect(isUnread("2026-11-15T10:00:30Z", watermarks["n1:s1"], 0)).toBe(false);
	});
});
