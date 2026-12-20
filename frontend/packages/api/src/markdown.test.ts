import { describe, expect, it } from "vitest";

import { preserveMarkdownDiagrams } from "./markdown";

describe("preserveMarkdownDiagrams", () => {
	it("把未围栏的制表符结构图包进文本代码块", () => {
		const diagram = [
			"输入：图片 / 用户参数",
			"  │",
			"  ▼",
			"01 图片输入       image-input   ──► StandardImage",
			"  │",
			"  ▼",
			"输出：制版文件",
		].join("\n");

		expect(preserveMarkdownDiagrams(diagram)).toBe(`\`\`\`text\n${diagram}\n\`\`\``);
	});

	it("已经围栏的代码块保持不动", () => {
		const content = "```\nA ──► B\nC ──► D\n```";
		expect(preserveMarkdownDiagrams(content)).toBe(content);
	});

	it("不误伤普通正文与 Markdown 表格", () => {
		const content = "看 A → B 即可。\n\n| a | b |\n| - | - |\n| 1 | 2 |";
		expect(preserveMarkdownDiagrams(content)).toBe(content);
	});

	it("识别 ASCII 框线结构图并保留 CRLF", () => {
		const content = "+-----+\r\n| box |\r\n+-----+";
		expect(preserveMarkdownDiagrams(content)).toBe(
			"```text\r\n+-----+\r\n| box |\r\n+-----+\r\n```",
		);
	});
});
