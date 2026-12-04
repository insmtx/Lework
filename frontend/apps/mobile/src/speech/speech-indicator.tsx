import { router, usePathname } from "expo-router";
import { Pressable, StyleSheet, Text, View } from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";

import type { Theme } from "../theme/theme";
import { useThemedStyles } from "../theme/use-theme";
import { useActiveSpeech } from "./use-speech";

/**
 * SpeechIndicator 只在离开原文视图时出现：原文页已有页内停止按钮，
 * 这里负责让用户翻到别处后仍能一键停掉后台朗读。
 */
export function SpeechIndicator() {
	const { source, stop } = useActiveSpeech();
	const pathname = usePathname();
	const insets = useSafeAreaInsets();
	const styles = useThemedStyles(createStyles);

	if (!source || source.view === pathname) return null;

	return (
		<View style={[styles.wrap, { bottom: insets.bottom + 12 }]} pointerEvents="box-none">
			<View style={styles.pill}>
				<Pressable
					accessibilityRole="button"
					accessibilityLabel={`正在朗读 ${source.label}，点击回到原文`}
					style={styles.main}
					onPress={() => router.navigate(source.href)}
				>
					<Text style={styles.icon}>▶</Text>
					<Text numberOfLines={1} style={styles.label}>
						正在朗读 · {source.label}
					</Text>
				</Pressable>
				<Pressable
					accessibilityRole="button"
					accessibilityLabel="停止朗读"
					style={styles.stop}
					onPress={stop}
				>
					<Text style={styles.stopText}>停止</Text>
				</Pressable>
			</View>
		</View>
	);
}

// 模块顶层工厂：useThemedStyles 只在主题切换时重建样式。
function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		wrap: { position: "absolute", left: 16, right: 16, alignItems: "center" },
		pill: {
			flexDirection: "row",
			alignItems: "center",
			maxWidth: "100%",
			borderRadius: 999,
			borderWidth: StyleSheet.hairlineWidth,
			borderColor: colors.border,
			backgroundColor: colors.surface,
			shadowColor: "#000",
			shadowOpacity: 0.15,
			shadowRadius: 8,
			elevation: 4,
		},
		main: {
			flexShrink: 1,
			flexDirection: "row",
			alignItems: "center",
			gap: 6,
			paddingVertical: 10,
			paddingLeft: 14,
			paddingRight: 8,
		},
		icon: { color: colors.accent, fontSize: 12 },
		label: { flexShrink: 1, color: colors.text, fontSize: 14 },
		stop: { paddingVertical: 10, paddingHorizontal: 14 },
		stopText: { color: colors.accent, fontSize: 14, fontWeight: "600" },
	});
}
