import { router } from "expo-router";
import { useState } from "react";
import { Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from "react-native";

import { usageSessionRoute } from "../../src/config";
import { projectDisplayName } from "../../src/projects/model";
import type { Theme } from "../../src/theme/theme";
import { useThemedStyles } from "../../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../../src/ui/app-shell-context";
import {
	formatCosts,
	formatDuration,
	formatTokens,
	type UsagePreset,
	usageRange,
} from "../../src/usage/format";
import { useUsageOverview } from "../../src/usage/use-usage";

const presets: Array<{ key: UsagePreset; label: string }> = [
	{ key: "today", label: "今天" },
	{ key: "7d", label: "7天" },
	{ key: "30d", label: "30天" },
];

/**
 * UsageScreen 是手机端的用量总览：总量、项目排行与会话列表。
 * 明细与核对在会话详情页，避免一屏塞满表格。
 */
export default function UsageScreen() {
	useScreenTitle("使用量");
	const styles = useThemedStyles(createStyles);
	const { settings, settingsLoading, projects: projectState } = useAppShell();
	const [preset, setPreset] = useState<UsagePreset>("7d");
	const overview = useUsageOverview(settings, preset);

	const totals = overview.summary?.totals;
	const known = overview.summary?.known;
	const buckets = overview.summary?.buckets ?? [];
	const projectNames = new Map(
		projectState.projects.map((project) => [project.key, projectDisplayName(project)]),
	);

	return (
		<ScrollView
			style={styles.screen}
			contentContainerStyle={styles.content}
			refreshControl={<RefreshControl refreshing={overview.loading} onRefresh={overview.refresh} />}
		>
			<View style={styles.segmented}>
				{presets.map((item) => (
					<Pressable
						key={item.key}
						style={[styles.segment, preset === item.key && styles.segmentActive]}
						accessibilityRole="button"
						accessibilityState={{ selected: preset === item.key }}
						onPress={() => setPreset(item.key)}
					>
						<Text style={[styles.segmentText, preset === item.key && styles.segmentTextActive]}>
							{item.label}
						</Text>
					</Pressable>
				))}
			</View>

			{settingsLoading ? <Text style={styles.hint}>正在加载…</Text> : null}
			{!settingsLoading && !settings ? (
				<Text style={styles.hint}>先在设置里连接控制面。</Text>
			) : null}
			{overview.error ? (
				<Text style={styles.error} accessibilityRole="alert">
					{overview.error}
				</Text>
			) : null}

			{totals ? (
				<View style={styles.card}>
					<View style={styles.grid}>
						<Metric label="累计运行" value={formatDuration(totals.runtime_ms)} />
						<Metric label="模型轮次" value={String(totals.turns)} />
						<Metric label="会话" value={String(totals.sessions)} />
						<Metric label="成本" value={known?.cost ? formatCosts(totals.costs) : "—"} />
					</View>
					<Text style={styles.tokens}>
						tokens 输入 {known?.tokens ? formatTokens(totals.input_tokens) : "—"} / 输出{" "}
						{known?.tokens ? formatTokens(totals.output_tokens) : "—"} / 缓存读{" "}
						{known?.tokens ? formatTokens(totals.cache_read_tokens) : "—"}
					</Text>
				</View>
			) : null}

			{buckets.length > 0 ? (
				<View style={styles.card}>
					<Text style={styles.cardTitle}>项目</Text>
					{buckets.map((bucket) => (
						<View key={bucket.key} style={styles.row}>
							<View style={styles.rowMain}>
								<Text style={styles.rowTitle} numberOfLines={1}>
									{projectNames.get(bucket.key) ?? bucket.key}
								</Text>
								<Text style={styles.rowMeta} numberOfLines={1}>
									{bucket.turns} 轮
								</Text>
							</View>
							<View style={styles.rowSide}>
								<Text style={styles.rowValue}>{formatDuration(bucket.runtime_ms)}</Text>
								<Text style={styles.rowMeta}>{formatCosts(bucket.costs)}</Text>
							</View>
						</View>
					))}
				</View>
			) : null}

			<View style={styles.card}>
				<Text style={styles.cardTitle}>会话</Text>
				{overview.sessions.length === 0 ? (
					<Text style={styles.hint}>这段时间没有产生用量的会话</Text>
				) : (
					overview.sessions.map((session) => (
						<Pressable
							key={`${session.node_id}/${session.session_id}`}
							style={styles.row}
							onPress={() => router.push(usageSessionRoute(session.node_id, session.session_id))}
						>
							<View style={styles.rowMain}>
								<Text style={styles.rowTitle} numberOfLines={1}>
									{session.title || session.session_id}
								</Text>
								<Text style={styles.rowMeta} numberOfLines={1}>
									{session.turn_count} 轮 · {formatDuration(session.runtime_ms)} ·{" "}
									{session.cost_known ? formatCosts(session.costs) : "—"}
								</Text>
							</View>
							<Text style={styles.chevron}>›</Text>
						</Pressable>
					))
				)}
			</View>

			<Text style={styles.hint}>
				统计范围 {usageRange(preset).from.slice(0, 10)}{" "}
				至今天；数字由控制面按轮次派生，可点进会话核对。
			</Text>
		</ScrollView>
	);
}

function Metric({ label, value }: { label: string; value: string }) {
	const styles = useThemedStyles(createStyles);
	return (
		<View style={styles.metric}>
			<Text style={styles.metricLabel}>{label}</Text>
			<Text style={styles.metricValue}>{value}</Text>
		</View>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		screen: { flex: 1, backgroundColor: colors.background },
		content: { padding: 16, gap: 12, paddingBottom: 32 },
		segmented: { flexDirection: "row", gap: 8 },
		segment: {
			paddingHorizontal: 14,
			paddingVertical: 6,
			borderRadius: 999,
			borderWidth: 1,
			borderColor: colors.border,
		},
		segmentActive: { backgroundColor: colors.action, borderColor: colors.action },
		segmentText: { fontSize: 13, color: colors.textSecondary },
		segmentTextActive: { color: colors.onAccent, fontWeight: "600" },
		card: {
			backgroundColor: colors.surface,
			borderRadius: 12,
			borderWidth: 1,
			borderColor: colors.borderSubtle,
			padding: 12,
			gap: 10,
		},
		cardTitle: { fontSize: 13, fontWeight: "600", color: colors.textStrong },
		grid: { flexDirection: "row", flexWrap: "wrap", gap: 10 },
		metric: { width: "46%", gap: 2 },
		metricLabel: { fontSize: 11, color: colors.textMuted },
		metricValue: {
			fontSize: 20,
			fontWeight: "600",
			color: colors.text,
			fontVariant: ["tabular-nums"],
		},
		tokens: { fontSize: 11, color: colors.textMuted },
		rowSide: { alignItems: "flex-end", gap: 2 },
		rowValue: {
			fontSize: 12,
			fontWeight: "600",
			color: colors.text,
			fontVariant: ["tabular-nums"],
		},
		row: {
			flexDirection: "row",
			alignItems: "center",
			gap: 8,
			paddingVertical: 8,
			borderTopWidth: StyleSheet.hairlineWidth,
			borderTopColor: colors.borderSubtle,
		},
		rowMain: { flex: 1, gap: 2 },
		rowTitle: { fontSize: 13, fontWeight: "500", color: colors.text },
		rowMeta: { fontSize: 11, color: colors.textMuted },
		chevron: { fontSize: 18, color: colors.textSubtle },
		hint: { fontSize: 11, color: colors.textMuted },
		error: { fontSize: 12, color: colors.danger },
	});
}
