import { describe, expect, it } from "vitest";
import { forkBeforeAt, isTurnFinal } from "./conversation";
import type { Message } from "./types";

const ask = (id: string): Message => ({ id, role: "user", text: "q" });
const reply = (id: string, finish?: string): Message => ({
	id,
	role: "assistant",
	text: "a",
	finish,
});
const idle = (id: string): Message => ({ id, role: "idle", outcome: "succeeded" });

describe("isTurnFinal", () => {
	it("只有结束的助手回复算一轮对话", () => {
		expect(isTurnFinal(reply("msg_1", "stop"))).toBe(true);
		expect(isTurnFinal(reply("msg_1", "length"))).toBe(true);
		expect(isTurnFinal(reply("msg_1", "tool-calls"))).toBe(false);
		expect(isTurnFinal(reply("msg_1"))).toBe(false);
		expect(isTurnFinal(ask("msg_1"))).toBe(false);
	});
});

describe("forkBeforeAt", () => {
	it("取下一条实质消息作为边界，包含这一轮", () => {
		const messages = [ask("msg_1"), reply("msg_2", "stop"), ask("msg_3"), reply("msg_4", "stop")];
		expect(forkBeforeAt(messages, 1)).toBe("msg_3");
		expect(forkBeforeAt(messages, 3)).toBeUndefined();
	});

	it("跳过执行状态行", () => {
		const messages = [ask("msg_1"), reply("msg_2", "stop"), idle("msg_3"), ask("msg_4")];
		expect(forkBeforeAt(messages, 1)).toBe("msg_4");
	});
});
