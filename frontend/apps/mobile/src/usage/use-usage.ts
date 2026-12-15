import type { UsageSessionRow, UsageSummary } from "@lework/api";
import { useCallback, useEffect, useMemo, useState } from "react";

import { createClient } from "../api/client";
import type { Settings } from "../settings/settings";
import { localTimezone, type UsagePreset, usageRange } from "./format";

/** UsageNodeOption 是节点过滤器的展示项，来自用量状态接口。 */
export interface UsageNodeOption {
	id: string;
	name: string;
}

/**
 * useUsageOverview 拉取指定范围的汇总、每日趋势、会话列表与采集状态。
 *
 * 汇总按项目分组：手机一屏先看总量与趋势，再进会话看轮次。
 */
export function useUsageOverview(settings: Settings | null, preset: UsagePreset, nodeID?: string) {
	const [summary, setSummary] = useState<UsageSummary | null>(null);
	const [daily, setDaily] = useState<UsageSummary | null>(null);
	const [sessions, setSessions] = useState<UsageSessionRow[]>([]);
	const [nodes, setNodes] = useState<UsageNodeOption[]>([]);
	const [loading, setLoading] = useState(false);
	const [error, setError] = useState<string | null>(null);

	const client = useMemo(() => (settings ? createClient(settings) : null), [settings]);
	const range = useMemo(() => usageRange(preset), [preset]);
	const tz = useMemo(localTimezone, []);

	const refresh = useCallback(() => {
		if (!client) return;
		setLoading(true);
		const base = { ...range, tz, node: nodeID || undefined };
		Promise.all([
			client.getUsageSummary({ ...base, group_by: "project" }),
			client.getUsageSummary({
				...base,
				group_by: preset === "today" ? "hour" : "day",
			}),
			client.listUsageSessions({ ...base, limit: 50 }),
			client.getUsageStatus(),
		])
			.then(([summaryBody, dailyBody, sessionList, status]) => {
				setSummary(summaryBody);
				setDaily(dailyBody);
				setSessions(sessionList.sessions);
				setNodes(status.nodes.map((node) => ({ id: node.node_id, name: node.name })));
				setError(null);
			})
			.catch((caught: unknown) => {
				setError(caught instanceof Error ? caught.message : "无法加载用量");
			})
			.finally(() => setLoading(false));
	}, [client, nodeID, preset, range, tz]);

	useEffect(() => {
		refresh();
	}, [refresh]);

	return { summary, daily, sessions, nodes, range, loading, error, refresh };
}
