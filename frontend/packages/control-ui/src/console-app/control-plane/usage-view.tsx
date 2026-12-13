"use client";

import type {
	ProjectSummary,
	UsageBucket,
	UsageSessionDetail,
	UsageSessionRow,
	UsageStatus,
	UsageSummary,
	UsageTurn,
	UsageVerifyReport,
} from "@lework/api";
import { Button } from "@lework/ui/components/ui/button";
import { Activity, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { PageHeader } from "../../components/page-header";
import { useControlApi } from "../../context";
import {
	formatCosts,
	formatDuration,
	formatTokens,
	localTimezone,
	type UsagePreset,
	usageRange,
} from "./usage-format";

const presets: Array<{ key: UsagePreset; label: string }> = [
	{ key: "today", label: "今天" },
	{ key: "7d", label: "7天" },
	{ key: "30d", label: "30天" },
];

const groupOptions = [
	{ key: "project", label: "按项目" },
	{ key: "node", label: "按节点" },
	{ key: "model", label: "按模型" },
] as const;

type GroupBy = (typeof groupOptions)[number]["key"];

function formatTime(value: string | undefined): string {
	if (!value) return "—";
	const at = new Date(value);
	if (Number.isNaN(at.getTime())) return value;
	return at.toLocaleString("zh-CN", {
		month: "numeric",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
	});
}

/**
 * UsageView 是只读的用量总览：范围/过滤在顶部，汇总与趋势居中，会话明细
 * 展开后可直接核对。数字全部来自控制面的派生表，页面不做二次计算。
 */
export function UsageView() {
	const { client } = useControlApi();
	const [preset, setPreset] = useState<UsagePreset>("7d");
	const [groupBy, setGroupBy] = useState<GroupBy>("project");
	const [nodeFilter, setNodeFilter] = useState("");
	const [projectFilter, setProjectFilter] = useState("");
	const [summary, setSummary] = useState<UsageSummary | null>(null);
	const [daily, setDaily] = useState<UsageSummary | null>(null);
	const [sessions, setSessions] = useState<UsageSessionRow[]>([]);
	const [status, setStatus] = useState<UsageStatus | null>(null);
	const [nodes, setNodes] = useState<Array<{ id: string; name: string }>>([]);
	const [projects, setProjects] = useState<ProjectSummary[]>([]);
	const [loading, setLoading] = useState(true);
	const [error, setError] = useState<string | null>(null);
	const [openKey, setOpenKey] = useState<string | null>(null);
	const [detail, setDetail] = useState<UsageSessionDetail | null>(null);
	const [turns, setTurns] = useState<UsageTurn[]>([]);
	const [turnsTruncated, setTurnsTruncated] = useState(false);
	const [verify, setVerify] = useState<UsageVerifyReport | null>(null);
	const [verifying, setVerifying] = useState(false);

	const range = useMemo(() => usageRange(preset), [preset]);
	const tz = useMemo(localTimezone, []);

	const load = useCallback(async () => {
		setLoading(true);
		const base = {
			...range,
			tz,
			node: nodeFilter || undefined,
			project: projectFilter || undefined,
		};
		try {
			const [grouped, perDay, sessionList, health] = await Promise.all([
				client.getUsageSummary({ ...base, group_by: groupBy }),
				client.getUsageSummary({ ...base, group_by: "day" }),
				client.listUsageSessions({ ...base, limit: 50, order: "activity" }),
				client.getUsageStatus(),
			]);
			setSummary(grouped);
			setDaily(perDay);
			setSessions(sessionList.sessions);
			setStatus(health);
			setError(null);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法加载用量");
		} finally {
			setLoading(false);
		}
	}, [client, groupBy, nodeFilter, projectFilter, range, tz]);

	useEffect(() => {
		void load();
	}, [load]);

	useEffect(() => {
		Promise.all([client.listNodes(), client.listProjects()])
			.then(([nodeList, projectList]) => {
				setNodes(nodeList.map((node) => ({ id: node.id, name: node.name })));
				setProjects(projectList);
			})
			.catch(() => {
				// 过滤选项加载失败不影响读数；选择器保持为空即可。
			});
	}, [client]);

	const projectLabels = useMemo(
		() => new Map(projects.map((project) => [project.key, project.alias || project.canonical])),
		[projects],
	);
	const nodeNames = useMemo(() => new Map(nodes.map((node) => [node.id, node.name])), [nodes]);

	const loadDetail = async (nodeID: string, sessionID: string) => {
		try {
			const [detailBody, turnPage] = await Promise.all([
				client.getUsageSession(nodeID, sessionID),
				client.listUsageTurns(nodeID, sessionID, undefined, 100),
			]);
			setDetail(detailBody);
			setTurns(turnPage.turns);
			setTurnsTruncated(Boolean(turnPage.next));
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法加载会话明细");
		}
	};

	const openSession = async (row: UsageSessionRow) => {
		const key = `${row.node_id}/${row.session_id}`;
		if (openKey === key) {
			setOpenKey(null);
			setDetail(null);
			setVerify(null);
			return;
		}
		setOpenKey(key);
		setVerify(null);
		setTurnsTruncated(false);
		await loadDetail(row.node_id, row.session_id);
	};

	const runVerify = async (repair: boolean) => {
		if (!detail) return;
		setVerifying(true);
		try {
			const report = await client.verifyUsage({
				node_id: detail.session.node_id,
				session_id: detail.session.session_id,
				repair,
			});
			setVerify(report);
			if (report.repaired) {
				await loadDetail(detail.session.node_id, detail.session.session_id);
			}
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "核对失败");
		} finally {
			setVerifying(false);
		}
	};

	return (
		<div className="lework-page">
			<PageHeader
				icon={<Activity className="size-4" />}
				title="使用量"
				description="运行时长、轮次与成本按会话轮次派生，只读，不复制 OpenCode 状态。"
			/>

			<div className="lework-page-body space-y-4">
				<div className="flex flex-wrap items-center gap-2">
					<div className="lework-card flex items-center gap-1 p-1">
						{presets.map((item) => (
							<Button
								key={item.key}
								size="sm"
								variant={preset === item.key ? "default" : "ghost"}
								onClick={() => setPreset(item.key)}
							>
								{item.label}
							</Button>
						))}
					</div>
					<select
						aria-label="分组"
						className="h-8 rounded-md border bg-background px-2 text-xs"
						value={groupBy}
						onChange={(event) => setGroupBy(event.target.value as GroupBy)}
					>
						{groupOptions.map((option) => (
							<option key={option.key} value={option.key}>
								{option.label}
							</option>
						))}
					</select>
					<select
						aria-label="节点"
						className="h-8 rounded-md border bg-background px-2 text-xs"
						value={nodeFilter}
						onChange={(event) => setNodeFilter(event.target.value)}
					>
						<option value="">全部节点</option>
						{nodes.map((node) => (
							<option key={node.id} value={node.id}>
								{node.name}
							</option>
						))}
					</select>
					<select
						aria-label="项目"
						className="h-8 rounded-md border bg-background px-2 text-xs"
						value={projectFilter}
						onChange={(event) => setProjectFilter(event.target.value)}
					>
						<option value="">全部项目</option>
						{projects.map((project) => (
							<option key={project.key} value={project.key}>
								{project.alias || project.canonical}
							</option>
						))}
					</select>
					<Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
						<RefreshCw className={loading ? "size-3.5 animate-spin" : "size-3.5"} />
						刷新
					</Button>
				</div>

				{error ? (
					<p
						role="alert"
						className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
					>
						{error}
					</p>
				) : null}

				{loading && !summary ? (
					<p className="text-xs text-[var(--lework-text-subtle)]">正在加载用量…</p>
				) : null}

				{summary ? (
					<>
						<div className="grid grid-cols-2 gap-3 md:grid-cols-4">
							<Stat label="累计运行" value={formatDuration(summary.totals.runtime_ms)} />
							<Stat label="模型轮次" value={String(summary.totals.turns)} />
							<Stat label="会话" value={String(summary.totals.sessions)} />
							<Stat
								label="成本"
								value={summary.known.cost ? formatCosts(summary.totals.costs) : "—"}
							/>
						</div>
						<p className="text-xs text-[var(--lework-text-muted)]">
							tokens 输入 {summary.known.tokens ? formatTokens(summary.totals.input_tokens) : "—"} /
							输出 {summary.known.tokens ? formatTokens(summary.totals.output_tokens) : "—"} /
							缓存读 {summary.known.tokens ? formatTokens(summary.totals.cache_read_tokens) : "—"}
						</p>

						{daily && daily.buckets.some((bucket) => bucket.runtime_ms > 0) ? (
							<DailyBars buckets={daily.buckets} />
						) : null}

						<div className="lework-card overflow-hidden">
							<div className="border-b px-3 py-2 text-xs font-medium">分组</div>
							{summary.buckets.length === 0 ? (
								<p className="px-3 py-4 text-xs text-[var(--lework-text-subtle)]">
									这段时间没有用量
								</p>
							) : (
								summary.buckets.map((bucket) => (
									<div
										key={bucket.key}
										className="flex items-center gap-3 border-b px-3 py-2 text-xs last:border-b-0"
									>
										<span className="min-w-24 flex-1 truncate">
											{bucketLabel(bucket, groupBy, nodeNames, projectLabels)}
										</span>
										<span className="shrink-0 tabular-nums">
											{formatDuration(bucket.runtime_ms)}
										</span>
										<span className="shrink-0 tabular-nums text-[var(--lework-text-muted)]">
											{bucket.turns} 轮
										</span>
										<span className="shrink-0 tabular-nums text-[var(--lework-text-muted)]">
											{bucket.costs.length > 0 ? formatCosts(bucket.costs) : "—"}
										</span>
									</div>
								))
							)}
						</div>

						<div className="lework-card overflow-hidden">
							<div className="border-b px-3 py-2 text-xs font-medium">会话</div>
							{sessions.length === 0 ? (
								<p className="px-3 py-4 text-xs text-[var(--lework-text-subtle)]">
									这几天没有产生用量的会话
								</p>
							) : (
								sessions.map((session) => {
									const key = `${session.node_id}/${session.session_id}`;
									return (
										<div key={key} className="border-b last:border-b-0">
											<button
												type="button"
												className="flex w-full items-center gap-3 px-3 py-2 text-left text-xs hover:bg-[var(--lework-surface-muted)]"
												onClick={() => void openSession(session)}
											>
												<span className="min-w-24 flex-1 truncate font-medium">
													{session.title || session.session_id}
												</span>
												<span className="shrink-0 text-[var(--lework-text-subtle)]">
													{nodeNames.get(session.node_id) ?? session.node_id}
												</span>
												<span className="shrink-0 tabular-nums">
													{formatDuration(session.runtime_ms)}
												</span>
												<span className="shrink-0 tabular-nums text-[var(--lework-text-muted)]">
													{session.turn_count} 轮
												</span>
												<span className="shrink-0 tabular-nums text-[var(--lework-text-muted)]">
													{session.cost_known ? formatCosts(session.costs) : "—"}
												</span>
											</button>
											{openKey === key ? (
												<div className="space-y-2 border-t bg-[var(--lework-surface-muted)] px-3 py-2">
													<div className="flex flex-wrap items-center gap-2 text-xs">
														<Button
															size="sm"
															variant="outline"
															disabled={verifying}
															onClick={() => void runVerify(false)}
														>
															核对
														</Button>
														{verify ? (
															<span className="text-[var(--lework-text-muted)]">
																源端 {verify.source_turns} 轮 / 本地 {verify.stored_turns} 轮
																{verify.missing.length > 0 ? `，缺 ${verify.missing.length}` : ""}
																{verify.extra.length > 0
																	? `，多 ${verify.extra.length}（保留）`
																	: ""}
																{verify.mismatched.length > 0
																	? `，不一致 ${verify.mismatched.length}`
																	: ""}
																{verify.truncated ? "，已截断" : ""}
															</span>
														) : null}
														{verify && verify.repaired ? (
															<span className="text-[var(--lework-text-subtle)]">已修复</span>
														) : null}
														{verify &&
														(verify.missing.length > 0 || verify.mismatched.length > 0) ? (
															<Button
																size="sm"
																disabled={verifying}
																onClick={() => void runVerify(true)}
															>
																修复差异
															</Button>
														) : null}
														{detail?.diff ? (
															<span className="text-[var(--lework-text-subtle)]">
																引擎自报 − 本地求和：cost{" "}
																{(detail.diff.cost_micros ?? 0) / 1_000_000}
															</span>
														) : null}
													</div>
													{turns.length === 0 ? (
														<p className="text-xs text-[var(--lework-text-subtle)]">还没有轮次</p>
													) : (
														<div className="overflow-x-auto">
															<table className="w-full text-left text-xs">
																<thead className="text-[var(--lework-text-subtle)]">
																	<tr>
																		<th className="py-1 pr-3 font-medium">开始</th>
																		<th className="py-1 pr-3 font-medium">耗时</th>
																		<th className="py-1 pr-3 font-medium">模型</th>
																		<th className="py-1 pr-3 font-medium">tokens</th>
																		<th className="py-1 pr-3 font-medium">成本</th>
																	</tr>
																</thead>
																<tbody>
																	{turns.map((turn) => (
																		<tr key={turn.turn_id} className="border-t">
																			<td className="py-1 pr-3 whitespace-nowrap">
																				{formatTime(turn.started_at)}
																			</td>
																			<td className="py-1 pr-3 tabular-nums">
																				{formatDuration(turn.duration_ms)}
																			</td>
																			<td className="py-1 pr-3">
																				{turn.model_id || "—"}
																				{turn.copied ? (
																					<span className="ml-1 text-[var(--lework-text-subtle)]">
																						复制
																					</span>
																				) : null}
																			</td>
																			<td className="py-1 pr-3 tabular-nums">
																				{formatTokens(
																					(turn.input_tokens ?? 0) + (turn.output_tokens ?? 0),
																				)}
																			</td>
																			<td className="py-1 pr-3 tabular-nums">
																				{turn.cost_micros === undefined
																					? "—"
																					: formatCosts([
																							{
																								currency: turn.cost_currency ?? "",
																								micros: turn.cost_micros,
																							},
																						])}
																			</td>
																		</tr>
																	))}
																</tbody>
															</table>
														</div>
													)}
													{turnsTruncated ? (
														<p className="text-xs text-[var(--lework-text-subtle)]">
															只显示最近 100 轮，更多轮次请按会话查看
														</p>
													) : null}
												</div>
											) : null}
										</div>
									);
								})
							)}
						</div>

						{status ? <StatusBlock status={status} /> : null}
					</>
				) : null}
			</div>
		</div>
	);
}

function Stat({ label, value }: { label: string; value: string }) {
	return (
		<div className="lework-card px-3 py-2">
			<p className="text-xs text-[var(--lework-text-subtle)]">{label}</p>
			<p className="mt-1 text-lg font-semibold tabular-nums">{value}</p>
		</div>
	);
}

function DailyBars({ buckets }: { buckets: UsageBucket[] }) {
	const max = Math.max(...buckets.map((bucket) => bucket.runtime_ms), 1);
	return (
		<div className="lework-card px-3 py-3">
			<p className="mb-2 text-xs font-medium">每日运行时长</p>
			<div className="flex h-24 items-end gap-1">
				{buckets.map((bucket) => (
					<div
						key={bucket.key}
						title={`${bucket.key}：${formatDuration(bucket.runtime_ms)}`}
						className="min-w-1 flex-1 rounded-t bg-[var(--lework-accent)]"
						style={{ height: `${Math.max((bucket.runtime_ms / max) * 100, 2)}%` }}
					/>
				))}
			</div>
		</div>
	);
}

function StatusBlock({ status }: { status: UsageStatus }) {
	return (
		<div className="lework-card overflow-hidden">
			<div className="border-b px-3 py-2 text-xs font-medium">
				采集状态
				<span className="ml-2 font-normal text-[var(--lework-text-subtle)]">
					{status.leader.idle ? "无 leader" : `leader ${status.leader.owner}`}
				</span>
				{status.data_range.earliest ? (
					<span className="ml-2 font-normal text-[var(--lework-text-subtle)]">
						数据 {formatTime(status.data_range.earliest)} 起
					</span>
				) : null}
			</div>
			{status.nodes.length === 0 ? (
				<p className="px-3 py-4 text-xs text-[var(--lework-text-subtle)]">没有可见节点</p>
			) : (
				status.nodes.map((node) => (
					<div
						key={node.node_id}
						className="flex flex-wrap items-center gap-3 border-b px-3 py-2 text-xs last:border-b-0"
					>
						<span className="min-w-24 flex-1 truncate font-medium">{node.name}</span>
						<span className="shrink-0 text-[var(--lework-text-muted)]">
							{node.online ? "在线" : "离线"}
						</span>
						<span className="shrink-0 text-[var(--lework-text-subtle)]">
							上次 {formatTime(node.last_finished_at || node.last_started_at)}
						</span>
						<span className="shrink-0 text-[var(--lework-text-subtle)]">
							{node.sessions_seen} 会话
							{node.sessions_failed > 0 ? ` / ${node.sessions_failed} 失败` : ""}
						</span>
						{node.list_truncated ? (
							<span className="shrink-0 text-amber-600">会话列表被截断</span>
						) : null}
						{node.last_error ? (
							<span className="w-full truncate text-destructive">{node.last_error}</span>
						) : null}
					</div>
				))
			)}
		</div>
	);
}

function bucketLabel(
	bucket: UsageBucket,
	groupBy: GroupBy,
	nodeNames: Map<string, string>,
	projectLabels: Map<string, string>,
): string {
	if (groupBy === "node") return nodeNames.get(bucket.key) ?? bucket.key;
	if (groupBy === "project") return projectLabels.get(bucket.key) ?? bucket.key;
	return bucket.key;
}
