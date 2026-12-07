import type { CommandInfo, PromptSkill, SkillInfo } from "./types";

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
