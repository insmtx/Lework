import type { Message } from "./types";

function pad2(value: number): string {
	return String(value).padStart(2, "0");
}

/**
 * formatMessageTime 把消息创建时间格式化成对话里够用的一小段。
 *
 * 参考飞书：当天只显示时分，昨天带「昨天」，更早补月日，跨年再补年份；
 * 缺失或非法时间返回空串，让调用方直接省略时间而不是显示 Invalid Date。
 */
export function formatMessageTime(timestamp: number | undefined, now = Date.now()): string {
	if (!timestamp || !Number.isFinite(timestamp) || timestamp <= 0) return "";
	const date = new Date(timestamp);
	if (Number.isNaN(date.getTime())) return "";

	const current = new Date(now);
	const sameDay = (left: Date, right: Date) =>
		left.getFullYear() === right.getFullYear() &&
		left.getMonth() === right.getMonth() &&
		left.getDate() === right.getDate();
	const clock = `${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
	if (sameDay(date, current)) return clock;

	const yesterday = new Date(current.getFullYear(), current.getMonth(), current.getDate() - 1);
	if (sameDay(date, yesterday)) return `昨天 ${clock}`;

	const dateLabel = `${date.getMonth() + 1}月${date.getDate()}日`;
	if (date.getFullYear() === current.getFullYear()) return `${dateLabel} ${clock}`;
	return `${date.getFullYear()}年${dateLabel} ${clock}`;
}

/**
 * isTurnFinal 判断这条助手消息是否结束了一轮对话。
 *
 * OpenCode 在工具调用之间也会给助手消息写 finish="tool-calls"，那只是中途
 * 停靠；复制到这种位置分叉会得到半截上下文，所以只认其它结束值。
 */
export function isTurnFinal(message: Message): boolean {
	return message.role === "assistant" && Boolean(message.finish) && message.finish !== "tool-calls";
}

/**
 * runningTurnStartedAt 给出正在生成的助手轮次开始时间（毫秒）。
 *
 * 只认最后一条助手消息：同一会话同一时刻只有一个在跑的轮次。缺 completed
 * 说明它还在流式输出；被中断的轮次也不会补 completed，所以调用方还要结合
 * 会话的 running 状态，避免给中断的轮次一直计时。
 */
export function runningTurnStartedAt(messages: Message[]): number {
	const last = messages[messages.length - 1];
	if (last?.role !== "assistant") return 0;
	const created = last.time?.created ?? 0;
	return created > 0 && !last.time?.completed ? created : 0;
}

/**
 * forkBeforeAt 计算在 messages[index] 之后分叉的边界：fork 复制边界消息之前
 * 的历史，取「下一条实质消息」表示新会话包含 messages[index] 这场对话；已是
 * 最后一条时返回 undefined，OpenCode 会复制全部历史。
 */
export function forkBeforeAt(messages: Message[], index: number): string | undefined {
	for (let i = index + 1; i < messages.length; i += 1) {
		const message = messages[i];
		if (!message || message.role === "idle") continue;
		return message.id;
	}
	return undefined;
}
