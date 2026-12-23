import {
	backgroundResultKindLabel,
	backgroundResultStateLabel,
	type SyntheticBackgroundResult,
} from "@lework/api";
import { StyleSheet, Text, View } from "react-native";

import type { ColorScheme, Theme } from "../theme/theme";
import { useThemedStyles } from "../theme/use-theme";
import { MarkdownBody } from "./markdown";

/**
 * SyntheticResultCard 把 <background-result> 合成事件渲染成可读卡片。
 *
 * shell / codemode 的输出保持等宽原文，避免 Markdown 吃掉缩进和下划线；
 * 子代理、图片与视频正文继续按 Markdown 渲染。
 */
export function SyntheticResultCard({
	result,
	scheme,
	nodeID,
	directory,
}: {
	result: SyntheticBackgroundResult;
	scheme: ColorScheme;
	nodeID: string;
	directory: string;
}) {
	const styles = useThemedStyles(createStyles);
	const rawOutput = result.kind === "shell" || result.kind === "codemode";
	const summary = result.command ?? result.description ?? result.id ?? "";
	const stateStyle =
		result.state === "error"
			? styles.stateError
			: result.state === "completed"
				? styles.stateOk
				: null;

	return (
		<View style={styles.card}>
			<View style={styles.header}>
				<Text style={styles.kind}>{backgroundResultKindLabel(result.kind)}</Text>
				{summary ? (
					<Text style={styles.summary} numberOfLines={1}>
						{summary}
					</Text>
				) : (
					<View style={styles.summary} />
				)}
				<Text style={[styles.state, stateStyle]}>{backgroundResultStateLabel(result.state)}</Text>
			</View>
			{result.body ? (
				rawOutput ? (
					<Text selectable style={styles.output}>
						{result.body}
					</Text>
				) : (
					<View style={styles.markdown}>
						<MarkdownBody
							content={result.body}
							scheme={scheme}
							nodeID={nodeID}
							directory={directory}
						/>
					</View>
				)
			) : null}
		</View>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		card: {
			borderWidth: 1,
			borderColor: colors.border,
			borderRadius: 12,
			backgroundColor: colors.surface,
			overflow: "hidden",
		},
		header: {
			flexDirection: "row",
			alignItems: "center",
			gap: 6,
			paddingHorizontal: 10,
			paddingVertical: 8,
		},
		kind: {
			fontSize: 11,
			fontWeight: "600",
			color: colors.textSecondary,
			backgroundColor: colors.surfaceMuted,
			borderRadius: 4,
			paddingHorizontal: 6,
			paddingVertical: 2,
			overflow: "hidden",
		},
		summary: { flex: 1, fontSize: 12, fontFamily: "monospace", color: colors.textSecondary },
		state: { fontSize: 11, color: colors.textMuted },
		stateOk: { color: colors.success },
		stateError: { color: colors.danger },
		output: {
			borderTopWidth: 1,
			borderTopColor: colors.border,
			backgroundColor: colors.codeBackground,
			paddingHorizontal: 10,
			paddingVertical: 8,
			fontSize: 12,
			lineHeight: 18,
			fontFamily: "monospace",
			color: colors.codeText,
		},
		markdown: {
			borderTopWidth: 1,
			borderTopColor: colors.border,
			paddingHorizontal: 10,
			paddingVertical: 8,
		},
	});
}
