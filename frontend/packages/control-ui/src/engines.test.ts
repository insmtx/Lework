import { describe, expect, it } from "vitest";
import {
	availableEngines,
	engineLabel,
	hasAlwaysApproval,
	hasModelSelection,
	hasTerminal,
	sessionEngine,
} from "./engines";

describe("availableEngines", () => {
	it("节点缺失时只有 opencode", () => {
		expect(availableEngines(null)).toEqual(["opencode"]);
		expect(availableEngines(undefined)).toEqual(["opencode"]);
	});

	it("capabilities 为空时只有 opencode", () => {
		expect(availableEngines({ capabilities: [] })).toEqual(["opencode"]);
	});

	it("含 engine.dsh 时追加 dsh", () => {
		expect(availableEngines({ capabilities: ["engine.dsh"] })).toEqual(["opencode", "dsh"]);
	});

	it("含 engine.pi 时追加 pi", () => {
		expect(availableEngines({ capabilities: ["engine.pi"] })).toEqual(["opencode", "pi"]);
	});

	it("含 engine.codex 时追加 codex", () => {
		expect(availableEngines({ capabilities: ["engine.codex"] })).toEqual(["opencode", "codex"]);
	});

	it("顺序固定为 dsh、pi、codex，与 capability 顺序无关", () => {
		expect(
			availableEngines({ capabilities: ["engine.codex", "engine.pi", "engine.dsh"] }),
		).toEqual(["opencode", "dsh", "pi", "codex"]);
		expect(
			availableEngines({ capabilities: ["engine.dsh", "engine.codex", "engine.pi"] }),
		).toEqual(["opencode", "dsh", "pi", "codex"]);
	});

	it("每次返回新数组", () => {
		const node = { capabilities: ["engine.dsh", "engine.pi", "engine.codex"] };
		expect(availableEngines(node)).not.toBe(availableEngines(node));
	});
});

describe("sessionEngine", () => {
	it("缺省回退 opencode", () => {
		expect(sessionEngine({})).toBe("opencode");
	});

	it("保留 dsh", () => {
		expect(sessionEngine({ engine: "dsh" })).toBe("dsh");
	});

	it("保留 pi", () => {
		expect(sessionEngine({ engine: "pi" })).toBe("pi");
	});

	it("保留 codex", () => {
		expect(sessionEngine({ engine: "codex" })).toBe("codex");
	});
});

describe("engineLabel", () => {
	it("按引擎给出徽标文案", () => {
		expect(engineLabel("opencode")).toBe("OpenCode");
		expect(engineLabel("dsh")).toBe("DSH");
		expect(engineLabel("pi")).toBe("PI");
		expect(engineLabel("codex")).toBe("Codex");
	});
});

describe("hasTerminal", () => {
	it("codex/pi 无终端，dsh 有终端", () => {
		expect(hasTerminal("opencode")).toBe(true);
		expect(hasTerminal("dsh")).toBe(true);
		expect(hasTerminal("pi")).toBe(false);
		expect(hasTerminal("codex")).toBe(false);
	});
});

describe("hasAlwaysApproval", () => {
	it("dsh/pi 只允许一次/拒绝，其他引擎保留 always", () => {
		expect(hasAlwaysApproval("opencode")).toBe(true);
		expect(hasAlwaysApproval("dsh")).toBe(false);
		expect(hasAlwaysApproval("pi")).toBe(false);
		expect(hasAlwaysApproval("codex")).toBe(true);
	});
});

describe("hasModelSelection", () => {
	it("节点声明 model.list 时才有模型选择入口", () => {
		expect(hasModelSelection({ capabilities: ["model.list"] })).toBe(true);
		expect(hasModelSelection({ capabilities: [] })).toBe(false);
		expect(hasModelSelection(null)).toBe(false);
	});
});
