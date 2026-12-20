import type { CommandScope } from "@lework/api";

import type { Engine } from "../session/engine";

const commandNamePattern = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/;

/** validateCommandName 与节点 agent 使用同一名称白名单，提前给用户即时提示。 */
export function validateCommandName(name: string): string | null {
	const trimmed = name.trim();
	if (!trimmed) return "请输入命令名称";
	if (!commandNamePattern.test(trimmed)) {
		return "命令名称需以字母或数字开头，只能包含字母、数字、- 和 _，最长 64 个字符";
	}
	return null;
}

export function validateCommandPrompt(prompt: string): string | null {
	return prompt.trim() ? null : "请填写提示词正文";
}

export function commandHint(engine: Engine): string {
	if (engine === "pi") return "提示词中可使用 $ARGUMENTS、$@、$1 等变量。";
	if (engine === "codex") return "保存到 prompts 目录，使用时输入 /prompts:<name>。";
	return "提示词中可使用 $ARGUMENTS、$1 等变量。";
}

/** commandNotice 汇总不发请求的原因；null 表示当前选择可以查询命令列表。 */
export function commandNotice(input: {
	engine: Engine;
	scope: CommandScope;
	oldAgent: boolean;
	hasProject: boolean;
}): string | null {
	if (input.engine === "dsh") return "该引擎不支持文件方式管理斜杠命令";
	if (input.engine === "codex" && input.scope === "project") {
		return "Codex 不支持项目作用域的自定义命令";
	}
	if (input.scope === "project" && !input.hasProject) {
		return "该电脑没有可用项目，请先在项目中登记工作目录";
	}
	if (input.oldAgent) return "节点 agent 版本过旧，不支持自定义命令管理";
	return null;
}
