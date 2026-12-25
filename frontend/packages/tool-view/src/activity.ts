import {
	type EventTiming,
	formatDuration,
	type Message,
	reasoningText,
	timingDurationMs,
} from "@lework/api";

/** ProcessBucket 累计单个类别的次数、已知耗时与耗时未知的条数。 */
export interface ProcessBucket {
	count: number;
	durationMs: number;
	unknown: number;
}

export type ProcessKind =
	| "read"
	| "write"
	| "edit"
	| "shell"
	| "search"
	| "agent"
	| "other"
	| "thought";

/** ProcessCounts 按类别统计一段过程内容；类别来自后端 timing.category。 */
export type ProcessCounts = Record<ProcessKind, ProcessBucket>;

const PROCESS_KINDS: readonly ProcessKind[] = [
	"read",
	"write",
	"edit",
	"shell",
	"search",
	"agent",
	"other",
	"thought",
];

const TOOL_CATEGORIES = new Set<ProcessKind>([
	"read",
	"write",
	"edit",
	"shell",
	"search",
	"agent",
	"other",
]);

const UNITS: Record<ProcessKind, string> = {
	read: "次读取",
	write: "次写入",
	edit: "次编辑",
	shell: "次命令",
	search: "次搜索",
	agent: "个子代理",
	other: "个工具",
	thought: "段思考",
};

function emptyBucket(): ProcessBucket {
	return { count: 0, durationMs: 0, unknown: 0 };
}

function emptyCounts(): ProcessCounts {
	return {
		read: emptyBucket(),
		write: emptyBucket(),
		edit: emptyBucket(),
		shell: emptyBucket(),
		search: emptyBucket(),
		agent: emptyBucket(),
		other: emptyBucket(),
		thought: emptyBucket(),
	};
}

function toolCategory(category: string | undefined): ProcessKind {
	return category && TOOL_CATEGORIES.has(category as ProcessKind)
		? (category as ProcessKind)
		: "other";
}

function addTiming(bucket: ProcessBucket, timing?: EventTiming): void {
	if (!timing) return;
	const ms = timingDurationMs(timing);
	if (ms === undefined) bucket.unknown += 1;
	else bucket.durationMs += ms;
}

/** hasProcessContent 判断消息里是否有可统计的工具或思考内容。 */
export function hasProcessContent(message: Message): boolean {
	return (
		reasoningText(message) !== "" || (message.parts ?? []).some((part) => part.type === "tool")
	);
}

/** processCounts 汇总一段过程内容里的工具与思考条目。 */
export function processCounts(messages: readonly Message[]): ProcessCounts {
	const counts = emptyCounts();
	for (const message of messages) {
		for (const part of message.parts ?? []) {
			if (part.type === "reasoning") {
				if ((part.text ?? "").trim() !== "") {
					const bucket = counts.thought;
					bucket.count += 1;
					addTiming(bucket, part.timing);
				}
			} else if (part.type === "tool") {
				const bucket = counts[toolCategory(part.timing?.category)];
				bucket.count += 1;
				addTiming(bucket, part.timing);
			}
		}
	}
	return counts;
}

/** processLabel 生成「2 次命令 1.2s · 1 段思考」这样的一行计数与耗时。 */
export function processLabel(counts: ProcessCounts): string {
	return PROCESS_KINDS.filter((kind) => counts[kind].count > 0)
		.map((kind) => {
			const bucket = counts[kind];
			let label = `${bucket.count} ${UNITS[kind]}`;
			if (bucket.durationMs > 0) label += ` ${formatDuration(bucket.durationMs)}`;
			if (bucket.unknown > 0) label += `（${bucket.unknown} 耗时未知）`;
			return label;
		})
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
