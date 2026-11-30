import { describe, expect, it } from "vitest";
import { availableEngines, engineLabel, hasTerminal, sessionEngine } from "./engines";

describe("availableEngines", () => {
	it("节点缺失时只有 opencode", () => {
		expect(availableEngines(null)).toEqual(["opencode"]);
		expect(availableEngines(undefined)).toEqual(["opencode"]);
	});

	it("capabilities 为空时只有 opencode", () => {
		expect(availableEngines({ capabilities: [] })).toEqual(["opencode"]);
	});

	it("含 engine.codex 时追加 codex", () => {
		expect(availableEngines({ capabilities: ["engine.codex"] })).toEqual(["opencode", "codex"]);
	});

	it("每次返回新数组", () => {
		const node = { capabilities: ["engine.codex"] };
		expect(availableEngines(node)).not.toBe(availableEngines(node));
	});
});

describe("sessionEngine", () => {
	it("缺省回退 opencode", () => {
		expect(sessionEngine({})).toBe("opencode");
	});

	it("保留 codex", () => {
		expect(sessionEngine({ engine: "codex" })).toBe("codex");
	});
});

describe("engineLabel", () => {
	it("按引擎给出徽标文案", () => {
		expect(engineLabel("opencode")).toBe("OpenCode");
		expect(engineLabel("codex")).toBe("Codex");
	});
});

describe("hasTerminal", () => {
	it("codex 无终端", () => {
		expect(hasTerminal("opencode")).toBe(true);
		expect(hasTerminal("codex")).toBe(false);
	});
});
