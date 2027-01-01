import type { Message } from "@lework/api";
import {
	formatMessageTime,
	parseBackgroundResult,
	reasoningText,
	summarizeTimings,
	visibleReasoning,
} from "@lework/api";
import * as Clipboard from "expo-clipboard";
import { Check, Copy, GitFork, Square, Volume2 } from "lucide-react-native";
import { memo, useState } from "react";
import { Pressable, StyleSheet, Text, View } from "react-native";
import { sessionRoute } from "../config";
import { useSpeech } from "../speech/use-speech";
import type { Theme } from "../theme/theme";
import { useThemePreference } from "../theme/theme-context";
import { useTheme, useThemedStyles } from "../theme/use-theme";
import { LiveDuration } from "../ui/live-duration";
import { ToolCallCard } from "../ui/tool-call/tool-call-card";
import { MarkdownBody } from "./markdown";
import { messageText, rendersMarkdown, visibleToolParts } from "./messages";
import { SyntheticResultCard } from "./synthetic-result";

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
	const timing = summarizeTimings(
		(message.parts ?? []).flatMap((part) =>
			part.type === "reasoning" && part.timing ? [part.timing] : [],
		),
	);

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
				{timing.startedAt !== undefined || timing.label ? (
					<Text style={styles.reasoningTiming}>
						{timing.startedAt !== undefined ? (
							<LiveDuration startedAt={timing.startedAt} />
						) : (
							timing.label
						)}
					</Text>
				) : null}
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
	/** 这一轮已结束、节点也支持时，在操作行里多给一个分叉入口。 */
	canFork?: boolean;
	onFork?: () => void;
}) {
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	const { preferences } = useThemePreference();
	const text = messageText(message);
	const hasText = text.trim() !== "";
	const isUser = message.role === "user";
	const showCopy = hasText;
	const showSpeech = message.role !== "user" && hasText;
	const timeLabel = formatMessageTime(message.time?.created);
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

	const tools = visibleToolParts(message, preferences.toolDisplay);
	const backgroundResult = message.role === "synthetic" ? parseBackgroundResult(text) : null;
	// 非用户正文按 Markdown 渲染；用户输入保持纯文本。
	const markdown = rendersMarkdown(message) && hasText;
	const reasoning =
		!isUser && preferences.processDisplay !== "hidden" && reasoningText(message) !== "";

	// 过滤层已经会丢掉只剩隐藏过程的消息；这里兜底，保证空消息永远不占行。
	if (!hasText && tools.length === 0 && !reasoning && !message.error) return null;

	const body = markdown ? (
		<MarkdownBody content={text} scheme={theme.scheme} nodeID={nodeID} directory={directory} />
	) : (
		<Text selectable style={[styles.messageText, isUser && styles.userMessageText]}>
			{text}
		</Text>
	);

	return (
		<View style={[styles.turn, isUser ? styles.userTurn : styles.assistantTurn]}>
			{timeLabel ? <Text style={styles.messageTime}>{timeLabel}</Text> : null}
			{backgroundResult ? (
				<View style={styles.syntheticBlock}>
					{backgroundResult.prefix ? (
						<Text selectable style={styles.messageText}>
							{backgroundResult.prefix}
						</Text>
					) : null}
					<SyntheticResultCard
						result={backgroundResult}
						scheme={theme.scheme}
						nodeID={nodeID}
						directory={directory}
					/>
				</View>
			) : hasText ? (
				<View style={[styles.bubble, isUser ? styles.userBubble : styles.assistantBubble]}>
					{body}
				</View>
			) : null}
			{showCopy || showSpeech || canFork ? (
				<View style={styles.actions}>
					{showCopy ? (
						<Pressable
							accessibilityRole="button"
							accessibilityLabel={
								copied ? "已复制完整内容" : isUser ? "复制内容" : "复制完整内容 Markdown"
							}
							style={styles.actionButton}
							hitSlop={8}
							onPress={copyMarkdown}
						>
							{/* 与 PC 端同一套 lucide 图标，避免文本字形在不同字体下大小不一。 */}
							{copied ? (
								<Check size={16} color={theme.colors.textMuted} />
							) : (
								<Copy size={16} color={theme.colors.textMuted} />
							)}
						</Pressable>
					) : null}
					{showSpeech ? (
						<Pressable
							accessibilityRole="button"
							accessibilityLabel={speech.speaking ? "停止朗读" : "朗读此回复"}
							style={styles.actionButton}
							hitSlop={8}
							onPress={speech.toggle}
						>
							{speech.speaking ? (
								<Square size={16} color={theme.colors.textMuted} />
							) : (
								<Volume2 size={16} color={theme.colors.textMuted} />
							)}
						</Pressable>
					) : null}
					{canFork ? (
						<Pressable
							accessibilityRole="button"
							accessibilityLabel="这一轮之后分叉"
							style={styles.actionButton}
							hitSlop={8}
							onPress={() => onFork?.()}
						>
							<GitFork size={16} color={theme.colors.textMuted} />
						</Pressable>
					) : null}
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
		syntheticBlock: { alignSelf: "stretch", gap: 6 },
		messageTime: { fontSize: 11, color: colors.textMuted, fontVariant: ["tabular-nums"] },
		actions: { flexDirection: "row", alignItems: "center", gap: 2 },
		actionButton: { paddingHorizontal: 6, paddingVertical: 4 },
		userBubble: { backgroundColor: colors.userBubble, borderBottomRightRadius: 4 },
		// Markdown 段落带 width:100%、列表内容 flex:1；气泡若靠内容收缩，Yoga 会按
		// 第一段算出偏窄宽度并量错后续块高度，导致文字溢出压到相邻行。给助手气泡
		// 确定宽度，Markdown 才有稳定约束；PC 端的助手消息同样是定宽容器。
		assistantBubble: {
			width: "82%",
			backgroundColor: colors.messageBubble,
			borderTopLeftRadius: 4,
		},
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
		reasoningTiming: {
			marginLeft: "auto",
			fontSize: 11,
			color: colors.textMuted,
			fontVariant: ["tabular-nums"],
		},
		reasoningBody: { fontSize: 12, lineHeight: 18, color: colors.textSecondary },
		tools: { width: "100%", gap: 6 },
		noticeRow: { alignItems: "flex-start", paddingHorizontal: 4 },
		noticeError: { fontSize: 12, color: colors.danger },
		turnError: { maxWidth: "88%", paddingHorizontal: 4, fontSize: 12, color: colors.danger },
	});
}
