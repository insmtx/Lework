import { describe, expect, it } from "vitest";
import {
	applyTimingEvent,
	formatDuration,
	formatTimingDuration,
	overlayTimings,
	summarizeTimings,
	timingDurationMs,
	timingKey,
} from "./timing";
import type { ContentPart, EventTiming, Message } from "./types";

describe("timingDurationMs", () => {
	it("优先返回显式 duration_ms", () => {
		expect(
			timingDurationMs({
				kind: "tool",
				duration_ms: 1500,
				started_at: 1000,
				completed_at: 4000,
			}),
		).toBe(1500);
	});

	it("起止时间合法时计算差值", () => {
		expect(timingDurationMs({ kind: "tool", started_at: 1000, completed_at: 2750 })).toBe(1750);
	});

	it("起止倒置时返回 undefined", () => {
		expect(
			timingDurationMs({ kind: "tool", started_at: 2000, completed_at: 1000 }),
		).toBeUndefined();
	});

	it("缺一端或 0 时间戳时返回 undefined", () => {
		expect(timingDurationMs({ kind: "tool", started_at: 1000 })).toBeUndefined();
		expect(timingDurationMs({ kind: "tool", completed_at: 1000 })).toBeUndefined();
		expect(timingDurationMs({ kind: "tool", started_at: 0, completed_at: 1000 })).toBeUndefined();
		expect(timingDurationMs({ kind: "tool", started_at: 1000, completed_at: 0 })).toBeUndefined();
		expect(timingDurationMs({ kind: "tool", started_at: 0, completed_at: 0 })).toBeUndefined();
	});

	it("只有 duration_ms 时沿用显式值", () => {
		expect(timingDurationMs({ kind: "tool", duration_ms: 42 })).toBe(42);
		expect(timingDurationMs({ kind: "tool", duration_ms: 0 })).toBe(0);
	});

	it("无 timing 或空 timing 返回 undefined", () => {
		expect(timingDurationMs(undefined)).toBeUndefined();
		expect(timingDurationMs(null)).toBeUndefined();
		expect(timingDurationMs({ kind: "tool" })).toBeUndefined();
	});
});

describe("formatDuration", () => {
	it("保持毫秒、秒、分秒格式", () => {
		expect(formatDuration(850)).toBe("850ms");
		expect(formatDuration(1234)).toBe("1.2s");
		expect(formatDuration(65_000)).toBe("1m5s");
	});
});

describe("formatTimingDuration", () => {
	it("无 timing 时返回 undefined", () => {
		expect(formatTimingDuration(undefined)).toBeUndefined();
		expect(formatTimingDuration(null)).toBeUndefined();
	});

	it("有 timing 但没有时长时显示耗时未知", () => {
		expect(formatTimingDuration({ kind: "tool", status: "completed" })).toBe("耗时未知");
	});

	it("有 duration 时按统一格式显示", () => {
		expect(formatTimingDuration({ kind: "tool", duration_ms: 1234 })).toBe("1.2s");
	});

	it("合法的 0ms 显示 0ms", () => {
		expect(formatTimingDuration({ kind: "tool", duration_ms: 0 })).toBe("0ms");
		expect(formatTimingDuration({ kind: "tool", started_at: 1000, completed_at: 1000 })).toBe(
			"0ms",
		);
	});
});

describe("timingKey", () => {
	it("由 kind 与 id 组成，缺 id 时为空串", () => {
		expect(timingKey({ kind: "tool", id: "c1" })).toBe("tool:c1");
		expect(timingKey({ kind: "turn" })).toBe("turn:");
	});
});

describe("applyTimingEvent", () => {
	it("无 timing 或 id 为空时返回原 map", () => {
		const timings = new Map<string, EventTiming>();
		expect(applyTimingEvent(timings)).toBe(timings);
		expect(applyTimingEvent(timings, { kind: "tool", id: "", duration_ms: 1 })).toBe(timings);
		expect(applyTimingEvent(timings, { kind: "tool", duration_ms: 1 })).toBe(timings);
	});

	it("相同 key 覆盖为最新值", () => {
		const original = new Map<string, EventTiming>([
			["tool:c1", { kind: "tool", id: "c1", status: "running", started_at: 1000 }],
		]);
		const next = applyTimingEvent(original, {
			kind: "tool",
			id: "c1",
			status: "completed",
			duration_ms: 500,
			source: "derived",
		});
		expect(next).not.toBe(original);
		expect(next.get("tool:c1")?.status).toBe("completed");
		expect(next.get("tool:c1")?.duration_ms).toBe(500);
		expect(original.get("tool:c1")?.status).toBe("running");
	});

	it("不同 kind/id 并存", () => {
		let timings: ReadonlyMap<string, EventTiming> = new Map();
		timings = applyTimingEvent(timings, { kind: "turn", id: "m1", duration_ms: 1000 });
		timings = applyTimingEvent(timings, { kind: "tool", id: "c1", duration_ms: 400 });
		timings = applyTimingEvent(timings, { kind: "tool", id: "c2", duration_ms: 600 });
		expect([...timings.keys()]).toEqual(["turn:m1", "tool:c1", "tool:c2"]);
	});
});

function message(id: string, parts: Message["parts"]): Message {
	return { id, role: "assistant", parts };
}

describe("overlayTimings", () => {
	it("快照已有 timing 时保留快照权威值", () => {
		const snapshot = message("m1", [
			{
				type: "tool",
				tool: "bash",
				callID: "c1",
				timing: { kind: "tool", id: "c1", duration_ms: 900, source: "engine" },
			},
		]);
		const timings = new Map<string, EventTiming>([
			["tool:c1", { kind: "tool", id: "c1", duration_ms: 100, source: "derived" }],
		]);
		const result = overlayTimings([snapshot], timings);
		expect(result[0]).toBe(snapshot);
		expect(result[0]?.parts?.[0]).toBe(snapshot.parts?.[0]);
		expect(result[0]?.parts?.[0]?.timing?.duration_ms).toBe(900);
		expect(result[0]?.parts?.[0]?.timing?.source).toBe("engine");
	});

	it("快照 tool part 无 timing 时用 callID 匹配 derived 实时值补上", () => {
		const derived: EventTiming = {
			kind: "tool",
			id: "c1",
			status: "running",
			started_at: 5000,
			source: "derived",
		};
		const existing: EventTiming = {
			kind: "text",
			id: "m1:text:0",
			duration_ms: 200,
			source: "engine",
		};
		const toolPart: ContentPart = { type: "tool", tool: "bash", callID: "c1" };
		const textPart = { type: "text", text: "完成", timing: existing };
		const snapshot = message("m1", [toolPart, textPart]);
		const timings = new Map<string, EventTiming>([["tool:c1", derived]]);

		const result = overlayTimings([snapshot], timings);
		expect(result[0]).not.toBe(snapshot);
		expect(result[0]?.parts).not.toBe(snapshot.parts);
		expect(result[0]?.parts?.[0]).not.toBe(toolPart);
		expect(result[0]?.parts?.[0]?.timing).toEqual(derived);
		expect(result[0]?.parts?.[1]).toBe(textPart);
		expect(toolPart.timing).toBeUndefined();
	});

	it("实时 engine timing 不补到缺失的快照 part", () => {
		const snapshot = message("m1", [{ type: "tool", tool: "bash", callID: "c1" }]);
		const timings = new Map<string, EventTiming>([
			["tool:c1", { kind: "tool", id: "c1", duration_ms: 900, source: "engine" }],
		]);
		const result = overlayTimings([snapshot], timings);
		expect(result[0]).toBe(snapshot);
		expect(result[0]?.parts).toBe(snapshot.parts);
		expect(result[0]?.parts?.[0]?.timing).toBeUndefined();
	});

	it("无匹配时保持消息与 part 引用", () => {
		const part = { type: "tool", tool: "bash", callID: "c9" };
		const snapshot = message("m1", [part]);
		const timings = new Map<string, EventTiming>([
			["tool:c1", { kind: "tool", id: "c1", duration_ms: 900, source: "derived" }],
		]);
		const result = overlayTimings([snapshot], timings);
		expect(result[0]).toBe(snapshot);
		expect(result[0]?.parts).toBe(snapshot.parts);
		expect(result[0]?.parts?.[0]).toBe(part);
	});

	it("reasoning/text 按消息内独立 ordinal 匹配 derived 实时值", () => {
		const existingReasoning: EventTiming = {
			kind: "reasoning",
			id: "m1:reasoning:0",
			duration_ms: 1200,
			source: "engine",
		};
		const derivedReasoning: EventTiming = {
			kind: "reasoning",
			id: "m1:reasoning:1",
			status: "running",
			started_at: 3000,
			source: "derived",
		};
		const derivedText: EventTiming = {
			kind: "text",
			id: "m1:text:0",
			status: "completed",
			duration_ms: 700,
			source: "derived",
		};
		const derivedTool: EventTiming = {
			kind: "tool",
			id: "c1",
			status: "completed",
			duration_ms: 400,
			source: "derived",
		};
		const parts: NonNullable<Message["parts"]> = [
			{ type: "reasoning", text: "先想", timing: existingReasoning },
			{ type: "reasoning", text: "再想" },
			{ type: "text", text: "第一段" },
			{ type: "tool", tool: "bash", callID: "c1" },
			{ type: "text", text: "第二段" },
		];
		const snapshot = message("m1", parts);
		const timings = new Map<string, EventTiming>([
			[timingKey({ kind: "reasoning", id: "m1:reasoning:1" }), derivedReasoning],
			[timingKey({ kind: "text", id: "m1:text:0" }), derivedText],
			[timingKey({ kind: "tool", id: "c1" }), derivedTool],
		]);

		const result = overlayTimings([snapshot], timings);
		const resultParts = result[0]?.parts ?? [];
		expect(resultParts[0]).toBe(parts[0]);
		expect(resultParts[0]?.timing).toBe(existingReasoning);
		expect(resultParts[1]?.timing).toEqual(derivedReasoning);
		expect(resultParts[2]?.timing).toEqual(derivedText);
		expect(resultParts[3]?.timing).toEqual(derivedTool);
		expect(resultParts[4]?.timing).toBeUndefined();
		expect(parts[1]?.timing).toBeUndefined();
	});

	it("reasoning/text 的实时 engine timing 不补", () => {
		const snapshot = message("m1", [{ type: "reasoning", text: "思考" }]);
		const timings = new Map<string, EventTiming>([
			[
				timingKey({ kind: "reasoning", id: "m1:reasoning:0" }),
				{ kind: "reasoning", id: "m1:reasoning:0", duration_ms: 300, source: "engine" },
			],
		]);
		const result = overlayTimings([snapshot], timings);
		expect(result[0]).toBe(snapshot);
		expect(result[0]?.parts?.[0]?.timing).toBeUndefined();
	});
});

describe("summarizeTimings", () => {
	it("空数组返回未知标记为 false 且无文案", () => {
		expect(summarizeTimings([])).toEqual({ unknown: false });
	});

	it("单个 completed 返回格式化时长", () => {
		expect(
			summarizeTimings([
				{ kind: "reasoning", id: "m1:reasoning:0", status: "completed", duration_ms: 1500 },
			]),
		).toEqual({ label: "1.5s", unknown: false });
	});

	it("多个同 kind 累加已知时长", () => {
		expect(
			summarizeTimings([
				{ kind: "reasoning", id: "m1:reasoning:0", duration_ms: 1000 },
				{ kind: "reasoning", id: "m1:reasoning:1", duration_ms: 500 },
			]),
		).toEqual({ label: "1.5s", unknown: false });
	});

	it("running 且有 started_at 时返回最早 startedAt 并省略 label", () => {
		const result = summarizeTimings([
			{ kind: "tool", id: "c1", status: "running", started_at: 2000 },
			{ kind: "tool", id: "c2", status: "running", started_at: 1000 },
			{ kind: "tool", id: "c3", status: "completed", duration_ms: 500 },
		]);
		expect(result.startedAt).toBe(1000);
		expect(result.label).toBeUndefined();
		expect(result.unknown).toBe(true);
	});

	it("部分未知时标记并附加耗时未知", () => {
		expect(
			summarizeTimings([
				{ kind: "reasoning", id: "m1:reasoning:0", duration_ms: 1500 },
				{ kind: "reasoning", id: "m1:reasoning:1", status: "completed" },
			]),
		).toEqual({ label: "1.5s · 耗时未知", unknown: true });
	});

	it("全部未知时显示耗时未知", () => {
		expect(
			summarizeTimings([
				{ kind: "reasoning", id: "m1:reasoning:0", status: "failed" },
				{ kind: "reasoning", id: "m1:reasoning:1", status: "unknown" },
			]),
		).toEqual({ label: "耗时未知", unknown: true });
	});
});
