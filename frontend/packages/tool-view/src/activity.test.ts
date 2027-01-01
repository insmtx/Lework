import type { Message } from "@lework/api";
import { describe, expect, it } from "vitest";

import {
	groupProcessRows,
	hasProcessContent,
	type ProcessCounts,
	processCounts,
	processLabel,
} from "./activity";

function message(overrides: Partial<Message>): Message {
	return { id: "msg_test", role: "assistant", ...overrides };
}

function bucket(count = 0, durationMs = 0, unknown = 0) {
	return { count, durationMs, unknown };
}

function emptyCounts(): ProcessCounts {
	return {
		read: bucket(),
		write: bucket(),
		edit: bucket(),
		shell: bucket(),
		search: bucket(),
		agent: bucket(),
		other: bucket(),
		thought: bucket(),
	};
}

describe("processCounts", () => {
	it("按 timing.category 分桶并累计已知时长", () => {
		const counts = processCounts([
			message({
				parts: [
					{
						type: "reasoning",
						text: "先看目录",
						timing: { kind: "reasoning", duration_ms: 1500 },
					},
					{
						type: "tool",
						tool: "read",
						callID: "c1",
						timing: { kind: "tool", category: "read", duration_ms: 500 },
					},
					{
						type: "tool",
						tool: "write",
						callID: "c2",
						timing: { kind: "tool", category: "write", duration_ms: 300 },
					},
					{
						type: "tool",
						tool: "edit",
						callID: "c3",
						timing: { kind: "tool", category: "edit", duration_ms: 200 },
					},
					{
						type: "tool",
						tool: "shell",
						callID: "c4",
						timing: { kind: "tool", category: "shell", duration_ms: 1200 },
					},
					{
						type: "tool",
						tool: "grep",
						callID: "c5",
						timing: { kind: "tool", category: "search", duration_ms: 100 },
					},
					{
						type: "tool",
						tool: "task",
						callID: "c6",
						timing: { kind: "tool", category: "agent", duration_ms: 4000 },
					},
					{
						type: "tool",
						tool: "question",
						callID: "c7",
						timing: { kind: "tool", category: "other", duration_ms: 50 },
					},
				],
			}),
			message({
				parts: [
					{ type: "reasoning", text: "  " },
					{
						type: "tool",
						tool: "read",
						callID: "c8",
						timing: { kind: "tool", category: "read", status: "completed" },
					},
					{ type: "tool", tool: "bash", callID: "c9" },
				],
			}),
		]);

		expect(counts).toEqual({
			read: bucket(2, 500, 1),
			write: bucket(1, 300),
			edit: bucket(1, 200),
			shell: bucket(1, 1200),
			search: bucket(1, 100),
			agent: bucket(1, 4000),
			other: bucket(2, 50),
			thought: bucket(1, 1500),
		});
	});

	it("旧 agent 无 timing 时只计数不标 unknown", () => {
		const counts = processCounts([
			message({
				parts: [
					{ type: "tool", tool: "bash", callID: "c1" },
					{ type: "tool", tool: "read", callID: "c2" },
					{ type: "tool", tool: "task", callID: "c3" },
				],
			}),
		]);

		expect(counts.other).toEqual(bucket(3));
		expect(counts.read).toEqual(bucket());
		expect(counts.shell).toEqual(bucket());
	});
});

describe("processLabel", () => {
	it("按固定顺序拼接计数、已知时长与耗时未知", () => {
		expect(
			processLabel({
				...emptyCounts(),
				read: bucket(1, 300),
				shell: bucket(2, 1200, 1),
				agent: bucket(1, 2000),
				thought: bucket(3),
			}),
		).toBe("1 次读取 300ms · 2 次命令 1.2s（1 耗时未知） · 1 个子代理 2.0s · 3 段思考");
	});

	it("没有内容时为空串", () => {
		expect(processLabel(emptyCounts())).toBe("");
	});
});

describe("hasProcessContent", () => {
	it("识别工具与思考", () => {
		expect(hasProcessContent(message({ parts: [{ type: "tool", tool: "shell" }] }))).toBe(true);
		expect(hasProcessContent(message({ parts: [{ type: "reasoning", text: "想" }] }))).toBe(true);
	});

	it("纯文本或空消息不算过程内容", () => {
		expect(
			hasProcessContent(message({ text: "回答", parts: [{ type: "text", text: "回答" }] })),
		).toBe(false);
		expect(hasProcessContent(message({ parts: [] }))).toBe(false);
		expect(hasProcessContent(message({}))).toBe(false);
	});
});

describe("groupProcessRows", () => {
	it("连续隐藏过程合并成一行计数", () => {
		const rows = groupProcessRows(
			[
				message({
					id: "m1",
					parts: [
						{
							type: "reasoning",
							text: "想",
							timing: { kind: "reasoning", duration_ms: 800 },
						},
						{
							type: "tool",
							tool: "shell",
							timing: { kind: "tool", category: "shell", duration_ms: 1200 },
						},
					],
				}),
				message({
					id: "m2",
					parts: [
						{
							type: "tool",
							tool: "read",
							timing: { kind: "tool", category: "read", duration_ms: 300 },
						},
					],
				}),
			],
			() => false,
		);

		expect(rows).toEqual([
			{
				kind: "process",
				id: "process:m1",
				label: "1 次读取 300ms · 1 次命令 1.2s · 1 段思考 800ms",
			},
		]);
	});

	it("可见消息切断分组并保留原索引", () => {
		const rows = groupProcessRows(
			[
				message({
					id: "m1",
					parts: [{ type: "tool", tool: "shell", timing: { kind: "tool", category: "shell" } }],
				}),
				message({ id: "m2", text: "完成", parts: [{ type: "text", text: "完成" }] }),
				message({ id: "m3", parts: [{ type: "tool", tool: "shell" }] }),
			],
			(item) => (item.text ?? "") !== "",
		);

		expect(rows.map((row) => (row.kind === "process" ? row.label : row.message.id))).toEqual([
			"1 次命令（1 耗时未知）",
			"m2",
			"1 个工具",
		]);
		expect(rows[1]).toMatchObject({ kind: "message", index: 1 });
	});

	it("跳过没有任何内容的占位消息", () => {
		expect(groupProcessRows([message({ id: "m1" })], () => false)).toHaveLength(0);
	});

	it("无过程内容的隐藏占位消息不切断连续过程分组", () => {
		const rows = groupProcessRows(
			[
				message({
					id: "m1",
					parts: [{ type: "tool", tool: "shell", timing: { kind: "tool", category: "shell" } }],
				}),
				message({ id: "m2", role: "compaction" }),
				message({ id: "m3", role: "idle", outcome: "succeeded" }),
				message({ id: "m4", parts: [{ type: "reasoning", text: "继续" }] }),
				message({
					id: "m5",
					parts: [{ type: "tool", tool: "read", timing: { kind: "tool", category: "read" } }],
				}),
			],
			() => false,
		);

		expect(rows).toEqual([
			{
				kind: "process",
				id: "process:m1",
				label: "1 次读取（1 耗时未知） · 1 次命令（1 耗时未知） · 1 段思考",
			},
		]);
	});
});
