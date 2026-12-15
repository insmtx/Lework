import { describe, expect, it } from "vitest";

import {
	availableEngines,
	engineLabel,
	hasAlwaysApproval,
	hasModelSelection,
	sessionEngine,
} from "./engine";

describe("availableEngines", () => {
	it("按能力与固定顺序列出引擎", () => {
		expect(availableEngines({ capabilities: ["engine.codex", "engine.pi", "engine.dsh"] })).toEqual([
			"opencode",
			"dsh",
			"pi",
			"codex",
		]);
	});

	it("只开一个能力时只追加那一个", () => {
		expect(availableEngines({ capabilities: ["engine.dsh"] })).toEqual(["opencode", "dsh"]);
		expect(availableEngines({ capabilities: ["engine.pi"] })).toEqual(["opencode", "pi"]);
		expect(availableEngines({ capabilities: ["engine.codex"] })).toEqual(["opencode", "codex"]);
	});

	it("没有节点、没有能力或能力为空时只有 opencode", () => {
		expect(availableEngines({ capabilities: [] })).toEqual(["opencode"]);
		expect(availableEngines(null)).toEqual(["opencode"]);
		expect(availableEngines(undefined)).toEqual(["opencode"]);
	});

	it("每次返回新数组，调用方可以安全修改", () => {
		expect(availableEngines(null)).not.toBe(availableEngines(null));
	});
});

describe("sessionEngine", () => {
	it("识别 dsh、pi 与 codex，缺省回落到 opencode", () => {
		expect(sessionEngine({ engine: "dsh" })).toBe("dsh");
		expect(sessionEngine({ engine: "pi" })).toBe("pi");
		expect(sessionEngine({ engine: "codex" })).toBe("codex");
		expect(sessionEngine({ engine: undefined })).toBe("opencode");
		expect(sessionEngine({})).toBe("opencode");
	});
});

describe("engineLabel", () => {
	it("徽标文案固定为 OpenCode / DSH / PI / Codex", () => {
		expect(engineLabel("opencode")).toBe("OpenCode");
		expect(engineLabel("dsh")).toBe("DSH");
		expect(engineLabel("pi")).toBe("PI");
		expect(engineLabel("codex")).toBe("Codex");
	});
});

describe("hasAlwaysApproval", () => {
	it("dsh/pi 不接受 always，其余引擎提供 always", () => {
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
