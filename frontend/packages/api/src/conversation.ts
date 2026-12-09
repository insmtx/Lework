import type { Message } from "./types";

/**
 * conversationFinished 判断会话是否已结束：最后一条实质消息必须是跑完的
 * 助手回复。只看前一条是不够的——用户刚发出、还没回完时不能开放后续操作。
 */
export function conversationFinished(messages: Message[]): boolean {
	for (let index = messages.length - 1; index >= 0; index -= 1) {
		const message = messages[index];
		if (!message || message.role === "idle") continue;
		return message.role === "assistant" && Boolean(message.finish);
	}
	return false;
}
