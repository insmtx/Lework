import { describe, expect, it } from "vitest";
import {
	applyCommandToken,
	applySkillToken,
	parseCommand,
	parseSkillMentions,
	skillToken,
} from "./slash";

const commands = [
	{ name: "review", description: "" },
	{ name: "init", description: "" },
];

describe("parseCommand", () => {
	it("已知命令返回命令名与剩余文本", () => {
		expect(parseCommand("/review HEAD~1", commands)).toEqual({ name: "review", rest: "HEAD~1" });
	});

	it("未知命令与路径不触发", () => {
		expect(parseCommand("/nope x", commands)).toBeNull();
		expect(parseCommand("/etc/hosts", commands)).toBeNull();
	});
});

describe("applyCommandToken", () => {
	it("把命令放到开头，已有文字成为参数", () => {
		expect(applyCommandToken("hello", "review", commands)).toBe("/review hello");
		expect(applyCommandToken("/init hello", "review", commands)).toBe("/review hello");
	});

	it("不吞掉未知斜杠文本", () => {
		expect(applyCommandToken("/etc/hosts", "review", commands)).toBe("/review /etc/hosts");
	});

	it("忽略前导空白，不重复命令", () => {
		expect(applyCommandToken(" /review hi", "review", commands)).toBe("/review hi");
	});
});

describe("applySkillToken / skillToken", () => {
	it("末尾追加技能 token", () => {
		expect(applySkillToken("hi", "brainstorming")).toBe("hi @brainstorming ");
		expect(applySkillToken("", "brainstorming")).toBe("@brainstorming ");
		expect(skillToken("brainstorming")).toBe("@brainstorming ");
	});
});

describe("parseSkillMentions", () => {
	const skills = [{ id: "brainstorming" }, { id: "release" }];

	it("只保留命中目录技能的 @id，并按出现顺序去重", () => {
		expect(
			parseSkillMentions(
				"@brainstorming 和 @unknown、@release，再 @brainstorming；邮箱 a@brainstorming.com",
				skills,
			),
		).toEqual([{ id: "brainstorming" }, { id: "release" }]);
	});

	it("没有已知技能时返回空数组", () => {
		expect(parseSkillMentions("hello @brainstorming", [])).toEqual([]);
	});

	it("技能 id 带点号或斜杠也能识别", () => {
		const catalog = [{ id: "superpowers/brainstorming" }, { id: "v1.2" }];
		expect(parseSkillMentions("先 @superpowers/brainstorming 再 @v1.2。", catalog)).toEqual([
			{ id: "superpowers/brainstorming" },
			{ id: "v1.2" },
		]);
	});
});
