import type { UsageBucket } from "@lework/api";
import { LinearGradient } from "expo-linear-gradient";
import { router } from "expo-router";
import { MessageSquare } from "lucide-react-native";
import { useState } from "react";
import { Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from "react-native";

import { usageSessionRoute } from "../../src/config";
import { projectDisplayName } from "../../src/projects/model";
import type { Theme } from "../../src/theme/theme";
import { useTheme, useThemedStyles } from "../../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../../src/ui/app-shell-context";
import {
	dayLabel,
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
 * UsageScreen 是手机端的用量总览：总量、每日趋势、项目排行与会话列表。
 * 明细与核对在会话详情页，避免一屏塞满表格。
 */
export default function UsageScreen() {
	useScreenTitle("使用量");
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	const { settings, settingsLoading, projects: projectState } = useAppShell();
	const [preset, setPreset] = useState<UsagePreset>("7d");
	const overview = useUsageOverview(settings, preset);

	const totals = overview.summary?.totals;
	const known = overview.summary?.known;
	const buckets = overview.summary?.buckets ?? [];
	const daily = overview.daily?.buckets ?? [];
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
				<LinearGradient
					colors={[theme.colors.primarySofter, theme.colors.surface]}
					start={{ x: 0, y: 0 }}
					end={{ x: 1, y: 1 }}
					style={styles.hero}
				>
					<Text style={styles.heroLabel}>累计运行</Text>
					<Text style={styles.heroValue}>{formatDuration(totals.runtime_ms)}</Text>
					<Text style={styles.heroMeta}>
						{totals.turns} 轮 · {totals.sessions} 个会话
					</Text>
					<View style={styles.heroGrid}>
						<HeroMetric label="成本" value={known?.cost ? formatCosts(totals.costs) : "—"} />
						<HeroMetric
							label="输入 tokens"
							value={known?.tokens ? formatTokens(totals.input_tokens) : "—"}
						/>
						<HeroMetric
							label="输出 tokens"
							value={known?.tokens ? formatTokens(totals.output_tokens) : "—"}
						/>
						<HeroMetric
							label="缓存读"
							value={known?.tokens ? formatTokens(totals.cache_read_tokens) : "—"}
						/>
					</View>
				</LinearGradient>
			) : null}

			{daily.some((bucket) => bucket.runtime_ms > 0) ? (
				<View style={styles.card}>
					<View style={styles.cardHeader}>
						<Text style={styles.cardTitle}>每日运行</Text>
						<Text style={styles.cardHint}>
							峰值 {formatDuration(Math.max(...daily.map((bucket) => bucket.runtime_ms)))}
						</Text>
					</View>
					<TrendBars buckets={daily} />
				</View>
			) : null}

			{buckets.length > 0 ? (
				<View style={styles.card}>
					<Text style={styles.cardTitle}>项目</Text>
					<RankingBars buckets={buckets.slice(0, 8)} labels={projectNames} />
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
							style={styles.sessionRow}
							onPress={() => router.push(usageSessionRoute(session.node_id, session.session_id))}
						>
							<View style={styles.sessionIcon}>
								<MessageSquare size={15} color={theme.colors.accent} />
							</View>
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

function HeroMetric({ label, value }: { label: string; value: string }) {
	const styles = useThemedStyles(createStyles);
	return (
		<View style={styles.heroMetric}>
			<Text style={styles.heroMetricLabel}>{label}</Text>
			<Text style={styles.heroMetricValue}>{value}</Text>
		</View>
	);
}

function TrendBars({ buckets }: { buckets: Array<{ key: string; runtime_ms: number }> }) {
	const styles = useThemedStyles(createStyles);
	const max = Math.max(...buckets.map((bucket) => bucket.runtime_ms), 1);
	const tickEvery = buckets.length > 10 ? 7 : 1;
	return (
		<View style={styles.chart}>
			{buckets.map((bucket, index) => {
				const showTick = index === 0 || index === buckets.length - 1 || index % tickEvery === 0;
				return (
					<View key={bucket.key} style={styles.chartCol}>
						<View style={styles.chartTrack}>
							<View
								style={[styles.chartBar, { height: Math.max((bucket.runtime_ms / max) * 64, 3) }]}
							/>
						</View>
						<Text style={styles.chartLabel} numberOfLines={1}>
							{showTick ? dayLabel(bucket.key) : ""}
						</Text>
					</View>
				);
			})}
		</View>
	);
}

function RankingBars({ buckets, labels }: { buckets: UsageBucket[]; labels: Map<string, string> }) {
	const styles = useThemedStyles(createStyles);
	const max = Math.max(...buckets.map((bucket) => bucket.runtime_ms), 1);
	return (
		<View style={styles.ranking}>
			{buckets.map((bucket) => (
				<View key={bucket.key} style={styles.rankRow}>
					<View style={styles.rankTop}>
						<Text style={styles.rankLabel} numberOfLines={1}>
							{labels.get(bucket.key) ?? bucket.key}
						</Text>
						<Text style={styles.rankValue}>{formatDuration(bucket.runtime_ms)}</Text>
					</View>
					<View style={styles.rankTrack}>
						<View
							style={[
								styles.rankFill,
								{ width: `${Math.max((bucket.runtime_ms / max) * 100, 2)}%` },
							]}
						/>
					</View>
					<Text style={styles.rankMeta}>
						{bucket.turns} 轮 · {formatCosts(bucket.costs)}
					</Text>
				</View>
			))}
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
		hero: {
			borderRadius: 16,
			borderWidth: 1,
			borderColor: colors.primarySoft,
			padding: 16,
			gap: 4,
		},
		heroLabel: { fontSize: 11, fontWeight: "600", letterSpacing: 0.4, color: colors.textMuted },
		heroValue: {
			fontSize: 34,
			fontWeight: "700",
			letterSpacing: -0.8,
			color: colors.textStrong,
			fontVariant: ["tabular-nums"],
		},
		heroMeta: { fontSize: 12, color: colors.textMuted },
		heroGrid: {
			marginTop: 10,
			flexDirection: "row",
			flexWrap: "wrap",
			columnGap: 12,
			rowGap: 10,
		},
		heroMetric: { width: "46%", gap: 1 },
		heroMetricLabel: { fontSize: 10, color: colors.textMuted },
		heroMetricValue: {
			fontSize: 15,
			fontWeight: "600",
			color: colors.textStrong,
			fontVariant: ["tabular-nums"],
		},
		card: {
			backgroundColor: colors.surface,
			borderRadius: 14,
			borderWidth: 1,
			borderColor: colors.borderSubtle,
			padding: 14,
			gap: 10,
		},
		cardHeader: { flexDirection: "row", alignItems: "baseline", justifyContent: "space-between" },
		cardTitle: { fontSize: 13, fontWeight: "600", color: colors.textStrong },
		cardHint: { fontSize: 11, color: colors.textSubtle },
		chart: { flexDirection: "row", alignItems: "flex-end", gap: 3, marginTop: 4 },
		chartCol: { flex: 1, alignItems: "center", gap: 4 },
		chartTrack: { width: "100%", height: 64, justifyContent: "flex-end" },
		chartBar: { width: "100%", borderRadius: 999, backgroundColor: colors.accent, opacity: 0.9 },
		chartLabel: { fontSize: 9, color: colors.textSubtle },
		ranking: { gap: 10, marginTop: 2 },
		rankRow: { gap: 4 },
		rankTop: {
			flexDirection: "row",
			alignItems: "baseline",
			justifyContent: "space-between",
			gap: 8,
		},
		rankLabel: { flex: 1, fontSize: 12, fontWeight: "500", color: colors.text },
		rankValue: {
			fontSize: 12,
			fontWeight: "600",
			color: colors.textStrong,
			fontVariant: ["tabular-nums"],
		},
		rankTrack: {
			height: 6,
			borderRadius: 999,
			backgroundColor: colors.surfaceMuted,
			overflow: "hidden",
		},
		rankFill: { height: "100%", borderRadius: 999, backgroundColor: colors.accent, opacity: 0.85 },
		rankMeta: { fontSize: 10, color: colors.textSubtle },
		sessionRow: {
			flexDirection: "row",
			alignItems: "center",
			gap: 10,
			paddingTop: 10,
			borderTopWidth: StyleSheet.hairlineWidth,
			borderTopColor: colors.borderSubtle,
		},
		sessionIcon: {
			width: 30,
			height: 30,
			borderRadius: 9,
			alignItems: "center",
			justifyContent: "center",
			backgroundColor: colors.primarySofter,
		},
		rowMain: { flex: 1, gap: 2 },
		rowTitle: { fontSize: 13, fontWeight: "500", color: colors.text },
		rowMeta: { fontSize: 11, color: colors.textMuted },
		chevron: { fontSize: 18, color: colors.textSubtle },
		hint: { fontSize: 11, color: colors.textMuted },
		error: { fontSize: 12, color: colors.danger },
	});
}
