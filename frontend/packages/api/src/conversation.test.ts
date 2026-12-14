import { describe, expect, it } from "vitest";
import { forkBeforeAt, isTurnFinal, runningTurnStartedAt } from "./conversation";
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

describe("runningTurnStartedAt", () => {
	it("只给最后一个仍在生成的助手轮次计时", () => {
		const running = { ...reply("msg_2"), time: { created: 1_700_000_000_000 } };
		const done = {
			...reply("msg_2"),
			time: { created: 1_700_000_000_000, completed: 1_700_000_060_000 },
		};
		expect(runningTurnStartedAt([ask("msg_1"), running])).toBe(1_700_000_000_000);
		expect(runningTurnStartedAt([ask("msg_1"), done])).toBe(0);
		expect(runningTurnStartedAt([ask("msg_1")])).toBe(0);
		expect(runningTurnStartedAt([])).toBe(0);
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
