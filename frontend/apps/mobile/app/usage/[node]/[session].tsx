import type { UsageSessionDetail, UsageTurn, UsageVerifyReport } from "@lework/api";
import { LinearGradient } from "expo-linear-gradient";
import { useLocalSearchParams } from "expo-router";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from "react-native";

import { createClient } from "../../../src/api/client";
import type { Theme } from "../../../src/theme/theme";
import { useTheme, useThemedStyles } from "../../../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../../../src/ui/app-shell-context";
import {
	formatCosts,
	formatDuration,
	formatTokens,
	totalInputTokens,
} from "../../../src/usage/format";

/**
 * UsageSessionScreen 展示单个会话的轮次明细并支持按需核对。
 *
 * 核对直接对源会话翻页重算，不经过 session.list，因此子代理会话也能核对；
 * 「多出来的轮次」只报告不删除，修复操作只在网页/CLI 提供。
 */
export default function UsageSessionScreen() {
	const params = useLocalSearchParams<{ node?: string | string[]; session?: string | string[] }>();
	const nodeID = Array.isArray(params.node) ? (params.node[0] ?? "") : (params.node ?? "");
	const sessionID = Array.isArray(params.session)
		? (params.session[0] ?? "")
		: (params.session ?? "");
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	const { settings } = useAppShell();
	const [detail, setDetail] = useState<UsageSessionDetail | null>(null);
	const [turns, setTurns] = useState<UsageTurn[]>([]);
	const [truncated, setTruncated] = useState(false);
	const [verify, setVerify] = useState<UsageVerifyReport | null>(null);
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState<string | null>(null);

	useScreenTitle(detail?.session.title || "会话用量");

	const client = useMemo(() => (settings ? createClient(settings) : null), [settings]);

	const load = useCallback(async () => {
		if (!client || !nodeID || !sessionID) return;
		setBusy(true);
		try {
			const [body, page] = await Promise.all([
				client.getUsageSession(nodeID, sessionID),
				client.listUsageTurns(nodeID, sessionID, undefined, 100),
			]);
			setDetail(body);
			setTurns(page.turns);
			setTruncated(Boolean(page.next));
			setError(null);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法加载会话用量");
		} finally {
			setBusy(false);
		}
	}, [client, nodeID, sessionID]);

	useEffect(() => {
		void load();
	}, [load]);

	// 移动端只核对不修复：修复会改派生表，按设计留给网页与 CLI。
	const runVerify = async () => {
		if (!client) return;
		setBusy(true);
		try {
			const report = await client.verifyUsage({ node_id: nodeID, session_id: sessionID });
			setVerify(report);
			setError(null);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "核对失败");
		} finally {
			setBusy(false);
		}
	};

	const clean = verify ? verify.missing.length === 0 && verify.mismatched.length === 0 : false;

	return (
		<ScrollView
			style={styles.screen}
			contentContainerStyle={styles.content}
			refreshControl={<RefreshControl refreshing={busy} onRefresh={() => void load()} />}
		>
			{error ? (
				<Text style={styles.error} accessibilityRole="alert">
					{error}
				</Text>
			) : null}

			{detail ? (
				<LinearGradient
					colors={[theme.colors.primarySofter, theme.colors.surface]}
					start={{ x: 0, y: 0 }}
					end={{ x: 1, y: 1 }}
					style={styles.hero}
				>
					<Text style={styles.heroLabel}>本会话累计</Text>
					<Text style={styles.heroValue}>{formatDuration(detail.session.runtime_ms)}</Text>
					<Text style={styles.heroMeta} numberOfLines={2}>
						{detail.session.turn_count} 轮 ·{" "}
						{detail.session.cost_known ? formatCosts(detail.session.costs) : "成本未知"}
					</Text>
					<View style={styles.heroGrid}>
						<HeroMetric
							label="输入 tokens"
							value={
								detail.session.tokens_known
									? formatTokens(
											totalInputTokens(
												detail.session.input_tokens,
												detail.session.cache_read_tokens,
												detail.session.cache_write_tokens,
											),
										)
									: "—"
							}
						/>
						<HeroMetric
							label="输出 tokens"
							value={detail.session.tokens_known ? formatTokens(detail.session.output_tokens) : "—"}
						/>
						<HeroMetric
							label="其中缓存读"
							value={
								detail.session.tokens_known ? formatTokens(detail.session.cache_read_tokens) : "—"
							}
						/>
					</View>
					<Text style={styles.heroNote}>
						{detail.reported && detail.diff
							? `引擎自报 − 本地求和：cost ${((detail.diff.cost_micros ?? 0) / 1_000_000).toFixed(2)}，输入 ${
									detail.diff.input_tokens ?? 0
								} tokens`
							: "引擎未上报会话级成本，只展示轮次求和。"}
					</Text>
				</LinearGradient>
			) : null}

			<View style={styles.actions}>
				<Pressable
					style={[styles.button, busy && styles.buttonBusy]}
					disabled={busy}
					onPress={() => void runVerify()}
				>
					<Text style={styles.buttonText}>{busy ? "核对中…" : "核对用量"}</Text>
				</Pressable>
			</View>

			{verify ? (
				<View style={[styles.card, clean ? styles.cardOk : styles.cardWarn]}>
					<Text style={styles.cardTitle}>核对结果</Text>
					<Text style={styles.meta}>
						源端 {verify.source_turns} 轮 / 本地 {verify.stored_turns} 轮
						{verify.truncated ? "（源端已截断）" : ""}
					</Text>
					<Text style={styles.meta}>
						缺 {verify.missing.length} · 多 {verify.extra.length}（保留） · 不一致{" "}
						{verify.mismatched.length}
					</Text>
					{verify.extra.length > 0 ? (
						<Text style={styles.hint}>多出来的轮次在源端已不可见，本地历史按口径保留。</Text>
					) : null}
				</View>
			) : null}

			<View style={styles.card}>
				<View style={styles.cardHeader}>
					<Text style={styles.cardTitle}>轮次</Text>
					<Text style={styles.hint}>{turns.length} 条</Text>
				</View>
				{turns.length === 0 ? (
					<Text style={styles.hint}>还没有轮次</Text>
				) : (
					turns.map((turn) => (
						<View key={turn.turn_id} style={styles.row}>
							<View style={styles.rowMain}>
								<Text style={styles.rowTitle} numberOfLines={1}>
									{formatTurnTime(turn.started_at)}
									{turn.copied ? " · 复制" : ""}
								</Text>
								<Text style={styles.rowMeta} numberOfLines={1}>
									{turn.model_id || "—"} ·{" "}
									{formatTokens(
										totalInputTokens(
											turn.input_tokens ?? 0,
											turn.cache_read_tokens,
											turn.cache_write_tokens,
										) + (turn.output_tokens ?? 0),
									)}{" "}
									tokens
								</Text>
							</View>
							<View style={styles.rowSide}>
								<Text style={styles.rowValue}>{formatDuration(turn.duration_ms)}</Text>
								<Text style={styles.rowMeta}>
									{turn.cost_micros === undefined
										? "—"
										: formatCosts([
												{ currency: turn.cost_currency ?? "", micros: turn.cost_micros },
											])}
								</Text>
							</View>
						</View>
					))
				)}
				{truncated ? <Text style={styles.hint}>只显示最近 100 轮</Text> : null}
			</View>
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

function formatTurnTime(value: string): string {
	const at = new Date(value);
	if (Number.isNaN(at.getTime())) return value;
	return at.toLocaleString("zh-CN", {
		month: "numeric",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
	});
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		screen: { flex: 1, backgroundColor: colors.background },
		content: { padding: 16, gap: 12, paddingBottom: 32 },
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
		heroMetric: { width: "30%", gap: 1 },
		heroMetricLabel: { fontSize: 10, color: colors.textMuted },
		heroMetricValue: {
			fontSize: 15,
			fontWeight: "600",
			color: colors.textStrong,
			fontVariant: ["tabular-nums"],
		},
		heroNote: { marginTop: 8, fontSize: 10, color: colors.textSubtle },
		card: {
			backgroundColor: colors.surface,
			borderRadius: 14,
			borderWidth: 1,
			borderColor: colors.borderSubtle,
			padding: 14,
			gap: 6,
		},
		cardOk: { borderColor: colors.success, backgroundColor: colors.surface },
		cardWarn: { borderColor: colors.warningBorder, backgroundColor: colors.warningSurface },
		cardHeader: { flexDirection: "row", alignItems: "baseline", justifyContent: "space-between" },
		cardTitle: { fontSize: 13, fontWeight: "600", color: colors.textStrong },
		meta: { fontSize: 11, color: colors.textMuted },
		hint: { fontSize: 11, color: colors.textMuted },
		error: { fontSize: 12, color: colors.danger },
		actions: { flexDirection: "row", gap: 8 },
		button: {
			paddingHorizontal: 16,
			paddingVertical: 9,
			borderRadius: 10,
			backgroundColor: colors.action,
		},
		buttonBusy: { opacity: 0.7 },
		buttonText: { fontSize: 13, fontWeight: "600", color: colors.onAccent },
		row: {
			flexDirection: "row",
			gap: 8,
			paddingVertical: 8,
			borderTopWidth: StyleSheet.hairlineWidth,
			borderTopColor: colors.borderSubtle,
		},
		rowMain: { flex: 1, gap: 2 },
		rowTitle: { fontSize: 12, color: colors.text },
		rowMeta: { fontSize: 11, color: colors.textMuted },
		rowSide: { alignItems: "flex-end", gap: 2 },
		rowValue: {
			fontSize: 12,
			fontWeight: "600",
			color: colors.text,
			fontVariant: ["tabular-nums"],
		},
	});
}
