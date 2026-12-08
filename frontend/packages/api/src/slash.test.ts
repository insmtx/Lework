import { describe, expect, it } from "vitest";
import {
	applyCommandToken,
	applySkillToken,
	applySlashMenuItem,
	findSlashMenuTrigger,
	matchingSlashMenuItems,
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

const menuCatalog = {
	skills: [
		{ id: "brainstorming", name: "Brainstorming", description: "先发散" },
		{ id: "superpowers/doc", name: "文档协作", description: "写文档" },
	],
	commands: [
		{ name: "review", description: "审查改动" },
		{ name: "init", description: "" },
	],
};

describe("findSlashMenuTrigger", () => {
	it("识别技能和开头命令的查询", () => {
		expect(findSlashMenuTrigger("@bra", 4)).toEqual({
			kind: "skill",
			start: 0,
			end: 4,
			query: "bra",
		});
		expect(findSlashMenuTrigger("/re", 3)).toEqual({
			kind: "command",
			start: 0,
			end: 3,
			query: "re",
		});
		expect(findSlashMenuTrigger("  /re", 5)).toEqual({
			kind: "command",
			start: 2,
			end: 5,
			query: "re",
		});
	});

	it("技能 id 里的斜杠属于查询", () => {
		expect(findSlashMenuTrigger("@superpowers/do", 15)).toEqual({
			kind: "skill",
			start: 0,
			end: 15,
			query: "superpowers/do",
		});
	});

	it("邮箱、词中 @ 和中途 / 不触发", () => {
		expect(findSlashMenuTrigger("a@b", 3)).toBeNull();
		expect(findSlashMenuTrigger("hi /re", 6)).toBeNull();
	});

	it("光标在触发词中间时不触发", () => {
		expect(findSlashMenuTrigger("@brains", 4)).toBeNull();
	});
});

describe("matchingSlashMenuItems", () => {
	it("按类型过滤并保持目录顺序", () => {
		expect(
			matchingSlashMenuItems(menuCatalog, { kind: "skill", query: "" }).map((item) => item.label),
		).toEqual(["@brainstorming", "@superpowers/doc"]);
		expect(
			matchingSlashMenuItems(menuCatalog, { kind: "command", query: "re" }).map(
				(item) => item.token,
			),
		).toEqual(["/review"]);
	});

	it("name 和 description 也参与匹配", () => {
		expect(
			matchingSlashMenuItems(menuCatalog, { kind: "skill", query: "先发散" }).map(
				(item) => item.key,
			),
		).toEqual(["skill:brainstorming"]);
		expect(
			matchingSlashMenuItems(menuCatalog, { kind: "command", query: "审查" }).map(
				(item) => item.key,
			),
		).toEqual(["command:review"]);
	});

	it("没有目录时返回空数组", () => {
		expect(matchingSlashMenuItems(undefined, { kind: "skill", query: "" })).toEqual([]);
	});
});

describe("applySlashMenuItem", () => {
	it("替换触发片段，并在后面补一个空格", () => {
		expect(
			applySlashMenuItem(
				"hi @bra",
				{ kind: "skill", start: 3, end: 7, query: "bra" },
				{
					kind: "skill",
					key: "skill:brainstorming",
					label: "@brainstorming",
					token: "@brainstorming",
				},
			),
		).toEqual({ text: "hi @brainstorming ", caret: 18 });
	});

	it("后面已有空白时不重复补空格，光标落在空格之后", () => {
		expect(
			applySlashMenuItem(
				"hi @bra done",
				{ kind: "skill", start: 3, end: 7, query: "bra" },
				{
					kind: "skill",
					key: "skill:brainstorming",
					label: "@brainstorming",
					token: "@brainstorming",
				},
			),
		).toEqual({ text: "hi @brainstorming done", caret: 18 });
	});

	it("开头命令替换后光标落在 token 之后", () => {
		expect(
			applySlashMenuItem(
				"/re",
				{ kind: "command", start: 0, end: 3, query: "re" },
				{
					kind: "command",
					key: "command:review",
					label: "/review",
					token: "/review",
				},
			),
		).toEqual({ text: "/review ", caret: 8 });
	});
});
