import { describe, expect, it } from "vitest";
import { conversationFinished } from "./conversation";
import type { Message } from "./types";

const reply = (finish?: string): Message => ({
	id: "msg_1",
	role: "assistant",
	text: "hi",
	finish,
});
const ask = (): Message => ({ id: "msg_2", role: "user", text: "next" });

describe("conversationFinished", () => {
	it("跑完的助手回复才算结束", () => {
		expect(conversationFinished([ask(), reply("stop")])).toBe(true);
		expect(conversationFinished([ask()])).toBe(false);
		expect(conversationFinished([ask(), reply()])).toBe(false);
	});

	it("忽略执行状态行", () => {
		expect(conversationFinished([ask(), reply("stop"), { id: "idle", role: "idle" }])).toBe(true);
		expect(conversationFinished([{ id: "idle", role: "idle" }])).toBe(false);
	});

	it("空会话不算结束", () => {
		expect(conversationFinished([])).toBe(false);
	});
});
