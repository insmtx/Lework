import type { Catalog } from "@lework/api";
import { useEffect, useState } from "react";

import { OptionSheet } from "../ui/option-sheet";
import { buildSkillCommandItems } from "./skill-command";

export interface SkillCommandSheetProps {
	visible: boolean;
	catalog?: Catalog;
	onPickCommand: (name: string) => void;
	onPickSkill: (id: string) => void;
	onClose: () => void;
}

const EMPTY: Catalog = { skills: [], commands: [] };

/** SkillCommandSheet 复用通用底部弹层：一级列技能，命令在二级。 */
export function SkillCommandSheet(props: SkillCommandSheetProps) {
	const [mode, setMode] = useState<"root" | "commands">("root");

	useEffect(() => {
		if (props.visible) setMode("root");
	}, [props.visible]);

	const items = buildSkillCommandItems(props.catalog ?? EMPTY, mode);

	const handleSelect = (key: string) => {
		if (key === "commands") {
			setMode("commands");
			return;
		}
		if (key.startsWith("cmd:")) {
			props.onPickCommand(key.slice(4));
			props.onClose();
			return;
		}
		if (key.startsWith("skill:")) {
			props.onPickSkill(key.slice(6));
			props.onClose();
		}
	};

	return (
		<OptionSheet
			visible={props.visible}
			title={mode === "root" ? "技能与命令" : "命令"}
			subtitle={mode === "root" ? "选中技能会插入到输入框" : "选中命令会放到输入框开头"}
			items={items}
			emptyText={mode === "root" ? "当前目录没有可用技能或命令" : "当前目录没有可用命令"}
			footerAction={
				mode === "commands" ? { label: "← 返回技能", onPress: () => setMode("root") } : undefined
			}
			onSelect={handleSelect}
			onClose={props.onClose}
		/>
	);
}
