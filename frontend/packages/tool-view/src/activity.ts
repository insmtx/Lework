import { type Message, reasoningText } from "@lework/api";

/** ProcessCounts 按类别统计一段过程内容；类别与 OpenCode 原生的 activity 行一致。 */
export interface ProcessCounts {
	command: number;
	edit: number;
	thought: number;
	read: number;
	tool: number;
}

const UNITS: Record<keyof ProcessCounts, string> = {
	command: "次命令",
	edit: "次编辑",
	thought: "段思考",
	read: "次读取",
	tool: "个工具",
};

function toolKind(name: string | undefined): Exclude<keyof ProcessCounts, "thought"> {
	if (name === "shell" || name === "bash") return "command";
	if (name === "read") return "read";
	if (name === "edit" || name === "write" || name === "patch") return "edit";
	return "tool";
}

/** hasProcessContent 判断消息里是否有可统计的工具或思考内容。 */
export function hasProcessContent(message: Message): boolean {
	return (
		reasoningText(message) !== "" || (message.parts ?? []).some((part) => part.type === "tool")
	);
}

/** processCounts 汇总一段过程内容里的工具与思考条目。 */
export function processCounts(messages: readonly Message[]): ProcessCounts {
	const counts: ProcessCounts = { command: 0, edit: 0, thought: 0, read: 0, tool: 0 };
	for (const message of messages) {
		for (const part of message.parts ?? []) {
			if (part.type === "reasoning") {
				if ((part.text ?? "").trim() !== "") counts.thought += 1;
			} else if (part.type === "tool") {
				counts[toolKind(part.tool)] += 1;
			}
		}
	}
	return counts;
}

/** processLabel 生成「2 次命令 · 1 段思考」这样的一行计数。 */
export function processLabel(counts: ProcessCounts): string {
	return (Object.keys(UNITS) as (keyof ProcessCounts)[])
		.filter((key) => counts[key] > 0)
		.map((key) => `${counts[key]} ${UNITS[key]}`)
		.join(" · ");
}

/** ChatRow 是消息流的一行：真实消息，或一段隐藏过程的计数摘要。 */
export type ChatRow =
	| { kind: "message"; message: Message; index: number }
	| { kind: "process"; id: string; label: string };

/**
 * groupProcessRows 把连续、且没有任何可见内容的工具/思考消息合并成一行计数。
 *
 * 与 OpenCode 原生的 activity 行一致：不逐条保留空记录，也不隐藏执行痕迹，
 * 而是显示「2 次命令 · 3 段思考」。没有任何内容的占位消息直接跳过。
 */
export function groupProcessRows(
	messages: readonly Message[],
	isVisible: (message: Message) => boolean,
): ChatRow[] {
	const rows: ChatRow[] = [];
	let group: Message[] = [];

	const flush = () => {
		if (group.length === 0) return;
		rows.push({
			kind: "process",
			id: `process:${group[0]?.id ?? "unknown"}`,
			label: processLabel(processCounts(group)),
		});
		group = [];
	};

	messages.forEach((message, index) => {
		if (isVisible(message)) {
			flush();
			rows.push({ kind: "message", message, index });
			return;
		}
		if (!hasProcessContent(message)) {
			flush();
			return;
		}
		group.push(message);
	});

	flush();
	return rows;
}
