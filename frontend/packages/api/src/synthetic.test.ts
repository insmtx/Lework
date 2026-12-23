import { describe, expect, it } from "vitest";

import { parseBackgroundResult } from "./synthetic";

describe("parseBackgroundResult", () => {
	it("解析含未转义引号与重定向符的 shell 命令和输出", () => {
		const text = [
			'<background-result kind="shell" id="sh_1" state="completed" command="grep -rIl "foo" /root 2>/dev/null | head">',
			"total 0",
			"grep: /root: Permission denied",
			"",
			"Exit code: 143 (SIGTERM)",
			"</background-result>",
		].join("\n");

		expect(parseBackgroundResult(text)).toEqual({
			prefix: "",
			kind: "shell",
			state: "completed",
			id: "sh_1",
			sessionID: undefined,
			command: 'grep -rIl "foo" /root 2>/dev/null | head',
			description: undefined,
			body: "total 0\ngrep: /root: Permission denied\n\nExit code: 143 (SIGTERM)",
		});
	});

	it("解析 subagent 的描述与 Markdown 正文", () => {
		const text =
			'<background-result kind="subagent" sessionID="ses_child" state="completed" description="调研 frontend">\n# 报告\n\n- 完成\n</background-result>';

		expect(parseBackgroundResult(text)).toMatchObject({
			kind: "subagent",
			sessionID: "ses_child",
			description: "调研 frontend",
			body: "# 报告\n\n- 完成",
		});
	});

	it("保留标签前的说明文字", () => {
		const text =
			'The following shell command was executed by the user:\n<background-result kind="shell" id="sh_2" state="completed" command="pwd">\n/tmp\n</background-result>';

		expect(parseBackgroundResult(text)).toMatchObject({
			prefix: "The following shell command was executed by the user:",
			kind: "shell",
			command: "pwd",
			body: "/tmp",
		});
	});

	it("解析 state 位于末尾的 codemode 事件", () => {
		const text =
			'<background-result kind="codemode" id="job_1" state="error">\nboom\n</background-result>';

		expect(parseBackgroundResult(text)).toMatchObject({
			kind: "codemode",
			id: "job_1",
			state: "error",
			body: "boom",
		});
	});

	it("非后台事件或残缺内容返回 null", () => {
		expect(parseBackgroundResult("**普通合成消息**")).toBeNull();
		expect(parseBackgroundResult('<background-result kind="shell">\nno close')).toBeNull();
		expect(
			parseBackgroundResult('<background-resultkind="shell">\nfoo\n</background-result>'),
		).toBeNull();
		expect(
			parseBackgroundResult('<background-result kind="shell">\nfoo\n</background-result> trailing'),
		).toBeNull();
	});
});
