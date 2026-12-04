import { describe, expect, it } from "vitest";
import { buildSkillCommandItems } from "./skill-command";

const catalog = {
	skills: [{ id: "brainstorming", name: "Brainstorming", description: "先发散" }],
	commands: [{ name: "review", description: "审查改动" }],
};

describe("buildSkillCommandItems", () => {
	it("一级第一项是命令入口，其后是技能", () => {
		const items = buildSkillCommandItems(catalog, "root");
		expect(items[0]?.key).toBe("commands");
		expect(items[1]).toMatchObject({
			key: "skill:brainstorming",
			label: "@brainstorming",
			detail: "先发散",
		});
	});

	it("一级没有技能时只有命令入口", () => {
		const items = buildSkillCommandItems({ skills: [], commands: catalog.commands }, "root");
		expect(items).toHaveLength(1);
		expect(items[0]?.key).toBe("commands");
	});

	it("二级是命令项", () => {
		const items = buildSkillCommandItems(catalog, "commands");
		expect(items[0]).toMatchObject({
			key: "cmd:review",
			label: "/review",
			detail: "审查改动",
		});
	});

	it("命令为空时入口禁用", () => {
		const items = buildSkillCommandItems({ skills: catalog.skills, commands: [] }, "root");
		expect(items[0]?.disabled).toBe(true);
	});
});
