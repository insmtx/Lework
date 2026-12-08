import type { Catalog, CommandInfo, PromptSkill, SkillInfo } from "./types";

/** parseCommand 只在首个 token 是当前目录已知命令时返回；路径和未知斜杠文本必须按普通消息发送。 */
export function parseCommand(
	text: string,
	commands: CommandInfo[],
): { name: string; rest: string } | null {
	const match = /^\/(\S+)(?:\s+([\s\S]*))?$/.exec(text.trim());
	if (!match) return null;
	const name = match[1] ?? "";
	if (!commands.some((command) => command.name === name)) return null;
	return { name, rest: (match[2] ?? "").trim() };
}

/** applyCommandToken 把命令放到草稿开头，原有文字变成命令参数；已存在的已知命令被替换。 */
export function applyCommandToken(draft: string, name: string, commands: CommandInfo[]): string {
	const source = draft.trimStart();
	const match = /^\/(\S+)\s*/.exec(source);
	const leading = match && commands.some((command) => command.name === match[1]) ? match[0] : "";
	const rest = source.slice(leading.length).trim();
	return rest ? `/${name} ${rest}` : `/${name} `;
}

/** applySkillToken 在草稿末尾追加技能引用，补一个空格避免与后文粘连。 */
export function applySkillToken(draft: string, id: string): string {
	const separator = draft === "" || /\s$/.test(draft) ? "" : " ";
	return `${draft}${separator}${skillToken(id)}`;
}

export function skillToken(id: string): string {
	return `@${id} `;
}

/**
 * parseSkillMentions 把草稿里的 @id 还原成 prompt 的 skills 字段。
 *
 * 只认当前目录存在的技能：OpenCode 服务端不会从文本解析 @，随便一个 @ 文本
 * 被当成技能会让整条 prompt 因 SkillNotFound 失败。按 id 逐个找完整 token，
 * 而不是用字符类扫描，因为技能 id 可能带点号或斜杠。
 */
export function parseSkillMentions(text: string, skills: Pick<SkillInfo, "id">[]): PromptSkill[] {
	const hits: { id: string; at: number }[] = [];
	for (const { id } of skills) {
		if (!id) continue;
		const token = `@${id}`;
		for (let from = 0; ; ) {
			const at = text.indexOf(token, from);
			if (at < 0) break;
			const before = at === 0 ? "" : text[at - 1];
			const after = text[at + token.length] ?? "";
			// 前后都不能紧贴单词字符，避免把邮箱 a@id 当成引用。
			if (!/\w/.test(before ?? "") && !/\w/.test(after)) {
				hits.push({ id, at });
				break;
			}
			from = at + 1;
		}
	}
	hits.sort((a, b) => a.at - b.at);

	const seen = new Set<string>();
	const mentions: PromptSkill[] = [];
	for (const hit of hits) {
		if (seen.has(hit.id)) continue;
		seen.add(hit.id);
		mentions.push({ id: hit.id });
	}
	return mentions;
}

export type SlashMenuKind = "command" | "skill";

export type SlashMenuTrigger = {
	kind: SlashMenuKind;
	start: number;
	end: number;
	query: string;
};

export type SlashMenuItem = {
	kind: SlashMenuKind;
	key: string;
	label: string;
	token: string;
	description?: string;
};

export function findSlashMenuTrigger(text: string, caret: number): SlashMenuTrigger | null {
	// 光标停在触发词中间时不算，避免选中后把后半截留在原地。
	const following = text[caret] ?? "";
	if (following !== "" && !/\s/.test(following)) return null;

	const prefix = text.slice(0, caret);
	const at = prefix.match(/(?:^|\s)@([^\s@#]*)$/);
	if (at) {
		const query = at[1] ?? "";
		return { kind: "skill", start: caret - query.length - 1, end: caret, query };
	}
	const slash = prefix.match(/^(\s*)\/([^\s@/#]*)$/);
	if (slash) {
		const query = slash[2] ?? "";
		return { kind: "command", start: (slash[1] ?? "").length, end: caret, query };
	}
	return null;
}

export function matchingSlashMenuItems(
	catalog: Pick<Catalog, "skills" | "commands"> | undefined,
	trigger: Pick<SlashMenuTrigger, "kind" | "query">,
): SlashMenuItem[] {
	if (!catalog) return [];
	const keyword = trigger.query.trim().toLowerCase();
	const matches = (text: string) => keyword === "" || text.toLowerCase().includes(keyword);

	if (trigger.kind === "command") {
		return catalog.commands
			.filter((command) => matches(`${command.name} ${command.description}`))
			.map((command) => ({
				kind: "command",
				key: `command:${command.name}`,
				label: `/${command.name}`,
				token: `/${command.name}`,
				description: command.description || undefined,
			}));
	}

	return catalog.skills
		.filter((skill) => matches(`${skill.id} ${skill.name} ${skill.description}`))
		.map((skill) => ({
			kind: "skill",
			key: `skill:${skill.id}`,
			label: `@${skill.id}`,
			token: `@${skill.id}`,
			description: skill.description || undefined,
		}));
}

export function applySlashMenuItem(
	text: string,
	trigger: SlashMenuTrigger,
	item: SlashMenuItem,
): { text: string; caret: number } {
	const following = text[trigger.end] ?? "";
	// 末尾或后面不是空白时补一个分隔空格；已有空白则不重复。
	const separator = following !== "" && /\s/.test(following) ? "" : " ";
	const tail = text.slice(trigger.end);
	const next = `${text.slice(0, trigger.start)}${item.token}${separator}${tail}`;
	// 后面已有一个空格时，光标越过它，接着输入才不会粘进 token。
	const skip = separator === "" && /[ \t]/.test(following) ? 1 : 0;
	return { text: next, caret: trigger.start + item.token.length + separator.length + skip };
}
