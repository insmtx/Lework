import type { Message } from "./types";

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
