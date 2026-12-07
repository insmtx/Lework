import type { ContentPart, Message } from "@lework/api";
import { visibleReasoning } from "@lework/api";

import type { ProcessDisplay, ToolDisplay } from "../settings/preferences";

/**
 * messageText 优先用聚合文本；部分消息只带 parts，需要现场拼。
 *
 * 只拼接 text part：reasoning 属于执行过程，不进正文气泡。
 */
export function messageText(message: Message): string {
	if (message.text) return message.text;
	if (!message.parts) return "";
	return message.parts
		.map((part) => (part.type === "text" ? (part.text ?? "") : ""))
		.filter((text) => text !== "")
		.join("\n");
}

/** toolParts 返回需要以执行过程展示的工具调用。 */
export function toolParts(message: Message): ContentPart[] {
	if (!message.parts) return [];
	return message.parts.filter((part) => part.type === "tool");
}

/** isInteractiveTool 标记需要用户回应的工具，过程展示隐藏时也不能一并藏掉。 */
function isInteractiveTool(part: ContentPart): boolean {
	return part.type === "tool" && part.tool === "question";
}

/**
 * visibleToolParts 按工具展示偏好挑出要渲染的工具。
 *
 * question 承载待回答的题干，隐藏它会让人无从作答，所以始终保留。
 */
export function visibleToolParts(message: Message, toolDisplay: ToolDisplay): ContentPart[] {
	return toolParts(message).filter((part) => toolDisplay !== "hidden" || isInteractiveTool(part));
}

/**
 * rendersMarkdown 决定正文是否按 Markdown 渲染。
 *
 * 除用户输入与 idle 结束标记外都按 Markdown 渲染：技能加载（skill）、合成
 * 上下文（synthetic）与系统消息（system）携带的同样是 Markdown 正文，PC 端
 * 也这样处理。用户输入保持纯文本，避免把用户打的星号、下划线当成格式吞掉。
 */
export function rendersMarkdown(message: Message): boolean {
	return message.role !== "user" && message.role !== "idle";
}

function failedRun(message: Message): boolean {
	return message.outcome === "error" || Boolean(message.error);
}

/**
 * shouldRenderMessage 决定一条消息是否进入列表。
 *
 * idle 是控制面合成的「本轮结束」标记，不是用户或助手的发言；成功时隐藏，
 * 失败时保留，让错误仍然可见。只有 reasoning 的消息同理不占位。
 */
export function shouldRenderMessage(message: Message): boolean {
	if (message.role === "idle") {
		return failedRun(message);
	}
	if (messageText(message) !== "") return true;
	if (toolParts(message).length > 0) return true;
	return Boolean(message.error);
}

/**
 * filterVisibleMessages 按展示偏好挑出会话流里真正要渲染的消息。
 *
 * 会话页与子代理页共用同一套规则：只有被隐藏的过程内容（工具/思考）的消息
 * 不该占位；需要回答的 question 与失败的 idle 结束标记仍要显示。
 */
export function filterVisibleMessages(
	messages: Message[],
	options: { toolDisplay: ToolDisplay; processDisplay: ProcessDisplay },
): Message[] {
	return messages.filter((message) => {
		if (message.role === "idle") return shouldRenderMessage(message);
		if (messageText(message) !== "") return true;
		if (message.error) return true;
		if (visibleToolParts(message, options.toolDisplay).length > 0) return true;
		return visibleReasoning(message, options.processDisplay) !== null;
	});
}
