import type { Catalog } from "@lework/api";

import type { OptionSheetItem } from "../ui/option-sheet";

/** buildSkillCommandItems 把目录映射成弹层条目；一级第一项固定是命令入口。 */
export function buildSkillCommandItems(
	catalog: Catalog,
	mode: "root" | "commands",
): OptionSheetItem[] {
	if (mode === "commands") {
		return catalog.commands.map((command) => ({
			key: `cmd:${command.name}`,
			label: `/${command.name}`,
			detail: command.description || undefined,
		}));
	}

	return [
		{
			key: "commands",
			label: "命令 ›",
			detail:
				catalog.commands.length > 0 ? `${catalog.commands.length} 条命令` : "当前目录没有命令",
			disabled: catalog.commands.length === 0,
		},
		...catalog.skills.map((skill) => ({
			key: `skill:${skill.id}`,
			label: `@${skill.id}`,
			detail: skill.description || undefined,
		})),
	];
}
