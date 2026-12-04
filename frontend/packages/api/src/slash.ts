import type { CommandInfo } from "./types";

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
