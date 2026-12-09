import type { Message } from "@lework/api";
import { reasoningText, visibleReasoning } from "@lework/api";
import * as Clipboard from "expo-clipboard";
import { memo, useState } from "react";
import { Pressable, StyleSheet, Text, View } from "react-native";
import { sessionRoute } from "../config";
import { useSpeech } from "../speech/use-speech";
import type { Theme } from "../theme/theme";
import { useThemePreference } from "../theme/theme-context";
import { useTheme, useThemedStyles } from "../theme/use-theme";
import { ToolCallCard } from "../ui/tool-call/tool-call-card";
import { MarkdownBody } from "./markdown";
import { messageText, rendersMarkdown, visibleToolParts } from "./messages";

/**
 * ReasoningCard 展示思考过程：brief 先给摘要，点开看完整；full 默认展开。
 *
 * 它和正文分开渲染：思考不是回复内容，塞进气泡会让用户以为模型说过这些话。
 */
export function ReasoningCard({ message, mode }: { message: Message; mode: "brief" | "full" }) {
	const styles = useThemedStyles(createStyles);
	const [expanded, setExpanded] = useState(mode === "full");
	const text = reasoningText(message);
	const preview = visibleReasoning(message, "brief");

	if (!text) return null;

	return (
		<View style={styles.reasoningCard}>
			<Pressable
				style={styles.reasoningHeader}
				onPress={() => setExpanded((open) => !open)}
				accessibilityLabel="展开或收起思考过程"
			>
				<Text style={styles.reasoningChevron}>{expanded ? "▾" : "▸"}</Text>
				<Text style={styles.reasoningLabel}>思考过程</Text>
			</Pressable>
			<Text selectable style={styles.reasoningBody} numberOfLines={expanded ? undefined : 2}>
				{expanded ? text : preview}
			</Text>
		</View>
	);
}

/**
 * MessageRow 渲染一条消息：正文气泡、思考过程、工具调用与错误。
 *
 * 会话页与子代理全屏页共用这一份渲染，避免子代理对话出现另一套样式。
 * nodeID 用于工具卡片的子代理详情与文件预览；sessionID 用于定位该会话
 * 下的子代理子会话。
 *
 * 消息流不再虚拟化，整页都会挂载；memo 让流式增量只重绘真正变化的那条
 * （mergeSnapshot 对没变的快照消息保持原对象引用），否则每次 delta 都要
 * 重走两百行的 markdown 比较。
 */
export const MessageRow = memo(function MessageRow({
	message,
	isLastMessage,
	nodeID,
	sessionID,
	directory,
	canFork = false,
	onFork,
}: {
	message: Message;
	/** 是否为本会话最后一条消息；最后一张工具卡片据此决定完成后的折叠时机。 */
	isLastMessage: boolean;
	nodeID: string;
	sessionID: string;
	/** 会话工作目录：正文里相对文件链接按它解析。 */
	directory: string;
	/** 节点与会话引擎都支持时允许从这条消息之前分叉。 */
	canFork?: boolean;
	onFork?: (message: Message) => void;
}) {
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	const { preferences } = useThemePreference();
	const text = messageText(message);
	const showSpeech = message.role !== "user" && text !== "";
	const speech = useSpeech({
		key: message.id,
		text,
		done: Boolean(message.finish),
		source: showSpeech ? { href: sessionRoute(nodeID, sessionID), label: "会话回复" } : undefined,
	});
	const [copied, setCopied] = useState(false);

	const copyMarkdown = async () => {
		await Clipboard.setStringAsync(text);
		setCopied(true);
		setTimeout(() => setCopied(false), 1500);
	};

	// 失败的 idle 是唯一会进入列表的 idle 消息：只留一行错误，不显示状态词。
	if (message.role === "idle") {
		return (
			<View style={styles.noticeRow}>
				<Text selectable style={styles.noticeError}>
					{message.error?.message ?? "本轮执行失败"}
				</Text>
			</View>
		);
	}

	const isUser = message.role === "user";
	const tools = visibleToolParts(message, preferences.toolDisplay);
	// 非用户正文按 Markdown 渲染；用户输入保持纯文本。
	const markdown = rendersMarkdown(message) && text !== "";
	const reasoning =
		!isUser && preferences.processDisplay !== "hidden" && reasoningText(message) !== "";
	const forkable = canFork && Boolean(onFork);

	const body = markdown ? (
		<MarkdownBody content={text} scheme={theme.scheme} nodeID={nodeID} directory={directory} />
	) : (
		<Text selectable style={[styles.messageText, isUser && styles.userMessageText]}>
			{text}
		</Text>
	);

	return (
		<View style={[styles.turn, isUser ? styles.userTurn : styles.assistantTurn]}>
			{text ? (
				isUser ? (
					<View style={[styles.bubble, styles.userBubble]}>{body}</View>
				) : (
					<View style={styles.assistantRow}>
						<View style={[styles.bubble, styles.assistantBubble]}>{body}</View>
						{showSpeech ? (
							<View style={styles.actions}>
								<Pressable
									accessibilityRole="button"
									accessibilityLabel={copied ? "已复制完整内容" : "复制完整内容 Markdown"}
									style={styles.actionButton}
									onPress={copyMarkdown}
								>
									{/* 与 PC 端 lucide Copy 一致：两个叠放的方框，不用剪贴板 emoji。 */}
									<Text style={styles.actionIcon}>{copied ? "✓" : "⧉"}</Text>
								</Pressable>
								<Pressable
									accessibilityRole="button"
									accessibilityLabel={speech.speaking ? "停止朗读" : "朗读此回复"}
									style={styles.actionButton}
									onPress={speech.toggle}
								>
									{/* 朗读用播放/停止字形，和复制按钮一样保持单色，不用彩色 emoji。 */}
									<Text style={styles.actionIcon}>{speech.speaking ? "⏹" : "▶"}</Text>
								</Pressable>
							</View>
						) : null}
					</View>
				)
			) : null}
			{forkable ? (
				<View style={isUser ? styles.forkRowEnd : styles.forkRowStart}>
					<Pressable
						accessibilityRole="button"
						accessibilityLabel="从这条消息之前分叉会话"
						style={styles.actionButton}
						onPress={() => onFork?.(message)}
					>
						{/* 分支字形，与 PC 端 GitFork 图标同义，不引入图标依赖。 */}
						<Text style={styles.actionIcon}>⑂</Text>
					</Pressable>
				</View>
			) : null}
			{reasoning ? (
				<ReasoningCard
					message={message}
					mode={preferences.processDisplay === "full" ? "full" : "brief"}
				/>
			) : null}
			{!isUser && tools.length > 0 ? (
				<View style={styles.tools}>
					{tools.map((part, index) => (
						<ToolCallCard
							key={part.callID || `${part.tool || "tool"}-${index}`}
							part={part}
							defaultExpanded={preferences.toolDisplay === "expanded"}
							isLast={isLastMessage && index === tools.length - 1}
							nodeID={nodeID}
							sessionID={sessionID}
							directory={directory}
						/>
					))}
				</View>
			) : null}
			{message.error ? (
				<Text selectable style={styles.turnError}>
					{message.error.message}
				</Text>
			) : null}
		</View>
	);
});

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		turn: { gap: 6 },
		userTurn: { alignItems: "flex-end" },
		assistantTurn: { alignItems: "flex-start" },
		bubble: { maxWidth: "82%", borderRadius: 18, paddingHorizontal: 14, paddingVertical: 10 },
		assistantRow: { flexDirection: "row", alignItems: "flex-end", gap: 6, maxWidth: "92%" },
		actions: { alignItems: "center", gap: 2, paddingBottom: 6 },
		actionButton: { paddingHorizontal: 4, paddingVertical: 2 },
		actionIcon: { fontSize: 14, color: colors.textMuted },
		forkRowEnd: { alignSelf: "flex-end", paddingHorizontal: 4 },
		forkRowStart: { alignSelf: "flex-start", paddingHorizontal: 4 },
		userBubble: { backgroundColor: colors.userBubble, borderBottomRightRadius: 4 },
		assistantBubble: { backgroundColor: colors.messageBubble, borderTopLeftRadius: 4 },
		messageText: { fontSize: 15, lineHeight: 21, color: colors.text },
		userMessageText: { color: colors.userBubbleText },
		reasoningCard: {
			alignSelf: "flex-start",
			maxWidth: "88%",
			backgroundColor: colors.surfaceMuted,
			borderRadius: 12,
			padding: 10,
			gap: 4,
		},
		reasoningHeader: { flexDirection: "row", alignItems: "center", gap: 6 },
		reasoningChevron: { width: 12, fontSize: 12, color: colors.textMuted },
		reasoningLabel: { fontSize: 12, fontWeight: "600", color: colors.textSecondary },
		reasoningBody: { fontSize: 12, lineHeight: 18, color: colors.textSecondary },
		tools: { width: "100%", gap: 6 },
		noticeRow: { alignItems: "flex-start", paddingHorizontal: 4 },
		noticeError: { fontSize: 12, color: colors.danger },
		turnError: { maxWidth: "88%", paddingHorizontal: 4, fontSize: 12, color: colors.danger },
	});
}
