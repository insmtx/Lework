import type { Message } from "@lework/api";
import { describe, expect, it } from "vitest";

import {
	messageText,
	rendersMarkdown,
	sessionRows,
	shouldRenderMessage,
	toolParts,
	visibleToolParts,
} from "./messages";

function message(overrides: Partial<Message>): Message {
	return { id: "msg_test", role: "assistant", ...overrides };
}

describe("shouldRenderMessage", () => {
	it("不渲染控制面合成的 idle 结束标记", () => {
		expect(shouldRenderMessage(message({ role: "idle", outcome: "succeeded" }))).toBe(false);
	});

	it("失败的 idle 仍要显示错误，不能被一起隐藏", () => {
		const failed = message({
			role: "idle",
			outcome: "error",
			error: { type: "run_failed", message: "boom" },
		});
		expect(shouldRenderMessage(failed)).toBe(true);
	});

	it("只有 reasoning 的助手消息不占位", () => {
		expect(shouldRenderMessage(message({ parts: [{ type: "reasoning", text: "thinking" }] }))).toBe(
			false,
		);
	});

	it("带工具调用的助手消息必须显示", () => {
		expect(shouldRenderMessage(message({ parts: [{ type: "tool", tool: "bash" }] }))).toBe(true);
	});

	it("没有文本的用户消息不显示", () => {
		expect(shouldRenderMessage(message({ role: "user", text: "" }))).toBe(false);
	});

	it("只有错误、没有文本的助手消息仍要显示", () => {
		expect(
			shouldRenderMessage(message({ error: { type: "model_error", message: "rate limited" } })),
		).toBe(true);
	});
});

describe("rendersMarkdown", () => {
	it("助手回复按 Markdown 渲染", () => {
		expect(rendersMarkdown(message({ role: "assistant" }))).toBe(true);
	});

	it("技能、合成与系统消息也按 Markdown 渲染", () => {
		expect(rendersMarkdown(message({ role: "skill", text: "# SKILL.md" }))).toBe(true);
		expect(rendersMarkdown(message({ role: "synthetic", text: "**报告**" }))).toBe(true);
		expect(rendersMarkdown(message({ role: "system", text: "## 指令" }))).toBe(true);
	});

	it("用户输入保持纯文本，不被 Markdown 改写", () => {
		expect(rendersMarkdown(message({ role: "user" }))).toBe(false);
	});

	it("合成的 idle 结束标记不渲染 Markdown", () => {
		expect(rendersMarkdown(message({ role: "idle" }))).toBe(false);
	});
});

describe("messageText", () => {
	it("优先使用聚合文本", () => {
		expect(
			messageText(
				message({
					text: "hello",
					parts: [{ type: "text", text: "ignored" }],
				}),
			),
		).toBe("hello");
	});

	it("没有聚合文本时拼接 text parts", () => {
		expect(
			messageText(
				message({
					parts: [
						{ type: "reasoning", text: "hidden" },
						{ type: "text", text: "line one" },
						{ type: "text", text: "line two" },
					],
				}),
			),
		).toBe("line one\nline two");
	});
});

describe("toolParts", () => {
	it("只返回工具调用，忽略 reasoning 与 text", () => {
		const parts = toolParts(
			message({
				parts: [
					{ type: "reasoning", text: "thinking" },
					{ type: "tool", tool: "bash", callID: "call_1" },
					{ type: "text", text: "done" },
				],
			}),
		);
		expect(parts.map((part) => part.callID)).toEqual(["call_1"]);
	});

	it("没有 parts 时返回空数组", () => {
		expect(toolParts(message({}))).toEqual([]);
	});
});

describe("sessionRows", () => {
	const options = { toolDisplay: "collapsed" as const, processDisplay: "brief" as const };
	const hidden = { toolDisplay: "hidden" as const, processDisplay: "hidden" as const };

	const ids = (rows: ReturnType<typeof sessionRows>) =>
		rows.map((row) => (row.kind === "message" ? row.message.id : row.label));

	it("保留有正文的消息，过滤只有成功 idle 的结束标记", () => {
		const messages = [
			message({ id: "m1", text: "hello" }),
			message({ id: "m2", role: "idle", outcome: "succeeded" }),
		];
		expect(ids(sessionRows(messages, options))).toEqual(["m1"]);
	});

	it("只有空白正文的消息不占位", () => {
		const messages = [message({ id: "m1", text: " \n " })];
		expect(sessionRows(messages, options)).toHaveLength(0);
	});

	it("连续隐藏的过程内容合并成一行计数", () => {
		const messages = [
			message({
				id: "m1",
				parts: [
					{
						type: "reasoning",
						text: "先看目录",
						timing: { kind: "reasoning", duration_ms: 800 },
					},
					{
						type: "tool",
						tool: "bash",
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
		];
		expect(sessionRows(messages, hidden)).toEqual([
			{
				kind: "process",
				id: "process:m1",
				label: "1 次读取 300ms · 1 次命令 1.2s · 1 段思考 800ms",
			},
		]);
	});

	it("无 timing 的工具仍按类别计数，不标耗时未知", () => {
		const messages = [message({ id: "m1", parts: [{ type: "tool", tool: "bash" }] })];
		expect(sessionRows(messages, hidden)).toEqual([
			{ kind: "process", id: "process:m1", label: "1 个工具" },
		]);
	});

	it("工具调用可见时逐条保留工具消息", () => {
		const messages = [message({ id: "m1", parts: [{ type: "tool", tool: "bash" }] })];
		expect(ids(sessionRows(messages, options))).toEqual(["m1"]);
	});

	it("过程内容全部隐藏时，需要回答的 question 仍然保留", () => {
		const messages = [message({ id: "m1", parts: [{ type: "tool", tool: "question" }] })];
		expect(ids(sessionRows(messages, hidden))).toEqual(["m1"]);
	});

	it("隐藏过程时 synthetic 事件不占位", () => {
		const messages = [message({ id: "m1", role: "synthetic", text: "后台完成" })];
		expect(sessionRows(messages, hidden)).toEqual([]);
		expect(ids(sessionRows(messages, options))).toEqual(["m1"]);
	});

	it("compaction 与成功 idle 占位消息不把连续过程拆成多行", () => {
		const messages = [
			message({ id: "m1", parts: [{ type: "tool", tool: "bash" }] }),
			message({ id: "m2", role: "compaction" }),
			message({ id: "m3", role: "idle", outcome: "succeeded" }),
			message({ id: "m4", parts: [{ type: "tool", tool: "read" }] }),
		];
		expect(sessionRows(messages, hidden)).toEqual([
			{ kind: "process", id: "process:m1", label: "2 个工具" },
		]);
	});
});

describe("visibleToolParts", () => {
	it("工具隐藏时只保留 question", () => {
		const parts = visibleToolParts(
			message({
				parts: [
					{ type: "tool", tool: "bash", callID: "call_1" },
					{ type: "tool", tool: "question", callID: "call_2" },
				],
			}),
			"hidden",
		);
		expect(parts.map((part) => part.callID)).toEqual(["call_2"]);
	});
});
