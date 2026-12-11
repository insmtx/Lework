import { StyleSheet, Text, View } from "react-native";

import type { Theme } from "../theme/theme";
import { useThemedStyles } from "../theme/use-theme";

/**
 * ProcessSummaryRow 用一行计数概括被隐藏的工具调用与思考过程。
 *
 * 原生 OpenCode 把连续的过程条目折成一行 activity；逐条留空记录会把会话流
 * 撑出大量没有内容的行。
 */
export function ProcessSummaryRow({ label }: { label: string }) {
	const styles = useThemedStyles(createStyles);
	return (
		<View style={styles.row}>
			<Text style={styles.label}>{label}</Text>
		</View>
	);
}

function createStyles(theme: Theme) {
	return StyleSheet.create({
		row: { alignSelf: "flex-start", paddingHorizontal: 4, paddingVertical: 2 },
		label: { fontSize: 12, lineHeight: 18, color: theme.colors.textSecondary },
	});
}
