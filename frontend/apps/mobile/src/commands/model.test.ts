import { describe, expect, it } from "vitest";
import { commandHint, commandNotice, validateCommandName, validateCommandPrompt } from "./model";

describe("commands model", () => {
	it("validates command names with the backend whitelist", () => {
		expect(validateCommandName("review")).toBeNull();
		expect(validateCommandName("fix-it_2")).toBeNull();
		expect(validateCommandName("")).toBe("请输入命令名称");
		expect(validateCommandName("../escape")).not.toBeNull();
		expect(validateCommandName(".hidden")).not.toBeNull();
		expect(validateCommandName("a".repeat(65))).not.toBeNull();
	});

	it("requires a non-empty prompt body", () => {
		expect(validateCommandPrompt("Fix $ARGUMENTS")).toBeNull();
		expect(validateCommandPrompt("   ")).toBe("请填写提示词正文");
	});

	it("returns the engine-specific prompt hint", () => {
		expect(commandHint("opencode")).toContain("$ARGUMENTS");
		expect(commandHint("pi")).toContain("$@");
		expect(commandHint("codex")).toContain("/prompts:<name>");
	});

	it("prioritizes unsupported engine and scope notices", () => {
		expect(
			commandNotice({ engine: "dsh", scope: "global", oldAgent: false, hasProject: true }),
		).toBe("该引擎不支持文件方式管理斜杠命令");
		expect(
			commandNotice({ engine: "codex", scope: "project", oldAgent: false, hasProject: true }),
		).toBe("Codex 不支持项目作用域的自定义命令");
		expect(
			commandNotice({ engine: "opencode", scope: "project", oldAgent: false, hasProject: false }),
		).toContain("没有可用项目");
		expect(
			commandNotice({ engine: "opencode", scope: "global", oldAgent: true, hasProject: true }),
		).toContain("节点 agent 版本过旧");
		expect(
			commandNotice({ engine: "opencode", scope: "global", oldAgent: false, hasProject: true }),
		).toBeNull();
	});
});
