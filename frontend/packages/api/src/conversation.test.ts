import { describe, expect, it } from "vitest";
import { forkBeforeAt, formatMessageTime, isTurnFinal, runningTurnStartedAt } from "./conversation";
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

describe("formatMessageTime", () => {
	const now = new Date(2026, 11, 17, 15, 30).getTime();
	const at = (...parts: [number, number, number, number, number]) => new Date(...parts).getTime();

	it("当天只显示时分", () => {
		expect(formatMessageTime(at(2026, 11, 17, 9, 5), now)).toBe("09:05");
	});

	it("昨天带「昨天」前缀", () => {
		expect(formatMessageTime(at(2026, 11, 16, 23, 59), now)).toBe("昨天 23:59");
	});

	it("同年更早显示月日与时分，跨年补年份", () => {
		expect(formatMessageTime(at(2026, 10, 2, 8, 7), now)).toBe("11月2日 08:07");
		expect(formatMessageTime(at(2025, 11, 31, 20, 0), now)).toBe("2025年12月31日 20:00");
	});

	it("缺失或非法时间返回空串", () => {
		expect(formatMessageTime(undefined, now)).toBe("");
		expect(formatMessageTime(0, now)).toBe("");
		expect(formatMessageTime(Number.NaN, now)).toBe("");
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
