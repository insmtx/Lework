import type { Message } from "@lework/api";
import { describe, expect, it } from "vitest";

import { groupProcessRows, hasProcessContent, processCounts, processLabel } from "./activity";

function message(overrides: Partial<Message>): Message {
	return { id: "msg_test", role: "assistant", ...overrides };
}

describe("processCounts", () => {
	it("按原生类别统计工具与思考", () => {
		const counts = processCounts([
			message({
				parts: [
					{ type: "reasoning", text: "先看目录" },
					{ type: "tool", tool: "shell", callID: "c1" },
					{ type: "tool", tool: "read", callID: "c2" },
					{ type: "tool", tool: "edit", callID: "c3" },
					{ type: "tool", tool: "task", callID: "c4" },
				],
			}),
			message({
				parts: [
					{ type: "reasoning", text: "  " },
					{ type: "tool", tool: "bash", callID: "c5" },
				],
			}),
		]);

		expect(counts).toEqual({ command: 2, edit: 1, thought: 1, read: 1, tool: 1 });
	});
});

describe("processLabel", () => {
	it("按固定顺序拼接非零计数", () => {
		expect(processLabel({ command: 2, edit: 1, thought: 3, read: 0, tool: 1 })).toBe(
			"2 次命令 · 1 次编辑 · 3 段思考 · 1 个工具",
		);
	});

	it("没有内容时为空串", () => {
		expect(processLabel({ command: 0, edit: 0, thought: 0, read: 0, tool: 0 })).toBe("");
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
						{ type: "reasoning", text: "想" },
						{ type: "tool", tool: "shell" },
					],
				}),
				message({ id: "m2", parts: [{ type: "tool", tool: "read" }] }),
			],
			() => false,
		);

		expect(rows).toEqual([
			{ kind: "process", id: "process:m1", label: "1 次命令 · 1 段思考 · 1 次读取" },
		]);
	});

	it("可见消息切断分组并保留原索引", () => {
		const rows = groupProcessRows(
			[
				message({ id: "m1", parts: [{ type: "tool", tool: "shell" }] }),
				message({ id: "m2", text: "完成", parts: [{ type: "text", text: "完成" }] }),
				message({ id: "m3", parts: [{ type: "tool", tool: "shell" }] }),
			],
			(item) => (item.text ?? "") !== "",
		);

		expect(rows.map((row) => (row.kind === "process" ? row.label : row.message.id))).toEqual([
			"1 次命令",
			"m2",
			"1 次命令",
		]);
		expect(rows[1]).toMatchObject({ kind: "message", index: 1 });
	});

	it("跳过没有任何内容的占位消息", () => {
		expect(groupProcessRows([message({ id: "m1" })], () => false)).toHaveLength(0);
	});
});
