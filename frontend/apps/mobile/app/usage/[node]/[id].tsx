import type { UsageSessionDetail, UsageTurn, UsageVerifyReport } from "@lework/api";
import { useLocalSearchParams } from "expo-router";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from "react-native";

import { createClient } from "../../../src/api/client";
import type { Theme } from "../../../src/theme/theme";
import { useThemedStyles } from "../../../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../../../src/ui/app-shell-context";
import { formatCosts, formatDuration, formatTokens } from "../../../src/usage/format";

/**
 * UsageSessionScreen 展示单个会话的轮次明细并支持按需核对。
 *
 * 核对直接对源会话翻页重算，不经过 session.list，因此子代理会话也能核对；
 * 「多出来的轮次」只报告不删除。
 */
export default function UsageSessionScreen() {
	const params = useLocalSearchParams<{ node?: string | string[]; id?: string | string[] }>();
	const nodeID = Array.isArray(params.node) ? (params.node[0] ?? "") : (params.node ?? "");
	const sessionID = Array.isArray(params.id) ? (params.id[0] ?? "") : (params.id ?? "");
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

	const runVerify = async (repair: boolean) => {
		if (!client) return;
		setBusy(true);
		try {
			const report = await client.verifyUsage({ node_id: nodeID, session_id: sessionID, repair });
			setVerify(report);
			if (report.repaired) await load();
			setError(null);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "核对失败");
		} finally {
			setBusy(false);
		}
	};

	const canRepair = Boolean(verify && (verify.missing.length > 0 || verify.mismatched.length > 0));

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
				<View style={styles.card}>
					<Text style={styles.title} numberOfLines={2}>
						{detail.session.title || detail.session.session_id}
					</Text>
					<Text style={styles.meta}>
						{detail.session.turn_count} 轮 · {formatDuration(detail.session.runtime_ms)} ·{" "}
						{detail.session.cost_known ? formatCosts(detail.session.costs) : "—"}
					</Text>
					<Text style={styles.meta}>
						tokens 输入{" "}
						{detail.session.tokens_known ? formatTokens(detail.session.input_tokens) : "—"} / 输出{" "}
						{detail.session.tokens_known ? formatTokens(detail.session.output_tokens) : "—"}
					</Text>
					{detail.reported && detail.diff ? (
						<Text style={styles.meta}>
							引擎自报 − 本地求和：cost {((detail.diff.cost_micros ?? 0) / 1_000_000).toFixed(2)}
							，输入 {detail.diff.input_tokens ?? 0} tokens
						</Text>
					) : (
						<Text style={styles.meta}>引擎未上报会话级成本，只展示轮次求和。</Text>
					)}
				</View>
			) : null}

			<View style={styles.actions}>
				<Pressable style={styles.button} disabled={busy} onPress={() => void runVerify(false)}>
					<Text style={styles.buttonText}>核对</Text>
				</Pressable>
				{canRepair ? (
					<Pressable style={styles.button} disabled={busy} onPress={() => void runVerify(true)}>
						<Text style={styles.buttonText}>修复差异</Text>
					</Pressable>
				) : null}
			</View>

			{verify ? (
				<View style={styles.card}>
					<Text style={styles.cardTitle}>核对结果</Text>
					<Text style={styles.meta}>
						源端 {verify.source_turns} 轮 / 本地 {verify.stored_turns} 轮
						{verify.truncated ? "（源端已截断）" : ""}
					</Text>
					<Text style={styles.meta}>
						缺 {verify.missing.length} · 多 {verify.extra.length}（保留） · 不一致{" "}
						{verify.mismatched.length}
						{verify.repaired ? " · 已修复" : ""}
					</Text>
					{verify.extra.length > 0 ? (
						<Text style={styles.hint}>多出来的轮次在源端已不可见，本地历史按口径保留。</Text>
					) : null}
				</View>
			) : null}

			<View style={styles.card}>
				<Text style={styles.cardTitle}>轮次</Text>
				{turns.length === 0 ? (
					<Text style={styles.hint}>还没有轮次</Text>
				) : (
					turns.map((turn) => (
						<View key={turn.turn_id} style={styles.row}>
							<View style={styles.rowMain}>
								<Text style={styles.rowTitle} numberOfLines={1}>
									{new Date(turn.started_at).toLocaleString("zh-CN", {
										month: "numeric",
										day: "numeric",
										hour: "2-digit",
										minute: "2-digit",
									})}
									{turn.copied ? " · 复制" : ""}
								</Text>
								<Text style={styles.rowMeta} numberOfLines={1}>
									{turn.model_id || "—"} ·{" "}
									{formatTokens((turn.input_tokens ?? 0) + (turn.output_tokens ?? 0))} tokens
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

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		screen: { flex: 1, backgroundColor: colors.background },
		content: { padding: 16, gap: 12, paddingBottom: 32 },
		card: {
			backgroundColor: colors.surface,
			borderRadius: 12,
			borderWidth: 1,
			borderColor: colors.borderSubtle,
			padding: 12,
			gap: 6,
		},
		title: { fontSize: 15, fontWeight: "600", color: colors.textStrong },
		cardTitle: { fontSize: 13, fontWeight: "600", color: colors.textStrong },
		meta: { fontSize: 11, color: colors.textMuted },
		hint: { fontSize: 11, color: colors.textMuted },
		error: { fontSize: 12, color: colors.danger },
		actions: { flexDirection: "row", gap: 8 },
		button: {
			paddingHorizontal: 14,
			paddingVertical: 8,
			borderRadius: 8,
			backgroundColor: colors.action,
		},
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
