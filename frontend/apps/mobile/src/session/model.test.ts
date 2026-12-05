import { describe, expect, it } from "vitest";

import { groupModels, isCurrentModel } from "./model";

describe("isCurrentModel", () => {
	it("空 provider 按 id 匹配（Codex）", () => {
		expect(isCurrentModel({ id: "gpt-x", name: "GPT X" }, { id: "gpt-x" })).toBe(true);
	});
	it("有 provider 时同时比 provider 和 id", () => {
		expect(
			isCurrentModel({ providerID: "p", id: "m", name: "M" }, { providerID: "q", id: "m" }),
		).toBe(false);
	});
});

describe("groupModels", () => {
	it("按 providerID 分组，空 provider 归默认", () => {
		expect(
			groupModels({
				models: [
					{ providerID: "p", id: "m1", name: "M1" },
					{ id: "c1", name: "C1" },
				],
			}).map((group) => group.group),
		).toEqual(["p", "默认"]);
	});
});
