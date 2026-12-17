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
import { ChartContainer, ChartTooltip, ChartTooltipContent } from "@lework/ui/components/ui/chart";
import { cn } from "@lework/ui/lib/utils";
import { Activity, ChevronDown, MessageSquare, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Area, AreaChart, CartesianGrid, XAxis, YAxis } from "recharts";
import { PageHeader } from "../../components/page-header";
import { useControlApi } from "../../context";
import {
	dayLabel,
	formatCosts,
	formatDuration,
	formatDurationTick,
	formatTokens,
	hourLabel,
	hourlyBuckets,
	localTimezone,
	sharePercent,
	totalInputTokens,
	type UsagePreset,
	usageRange,
} from "./usage-format";

const presets: Array<{ key: UsagePreset; label: string }> = [
	{ key: "today", label: "今天" },
	{ key: "7d", label: "7天" },
	{ key: "30d", label: "30天" },
];

type TrendMetric = "runtime" | "turns";

const trendMetrics: Array<{ key: TrendMetric; label: string }> = [
	{ key: "runtime", label: "运行时长" },
	{ key: "turns", label: "轮次" },
];

const groupOptions = [
	{ key: "project", label: "按项目" },
	{ key: "node", label: "按节点" },
	{ key: "model", label: "按模型" },
] as const;

type GroupBy = (typeof groupOptions)[number]["key"];

/** barFill 是趋势与排行共用的品牌渐变，暗色下仍然跟随 --lework-primary。 */
const barFill =
	"linear-gradient(180deg, var(--lework-primary) 0%, color-mix(in srgb, var(--lework-primary) 38%, transparent) 100%)";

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
 * UsageView 是只读的用量总览：顶部选范围，中间看趋势与排行，底部展开会话
 * 明细并核对。数字全部来自控制面的派生表，页面不做二次计算。
 */
export function UsageView() {
	const { client } = useControlApi();
	const [preset, setPreset] = useState<UsagePreset>("today");
	const [groupBy, setGroupBy] = useState<GroupBy>("project");
	const [metric, setMetric] = useState<TrendMetric>("runtime");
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
				client.getUsageSummary({
					...base,
					group_by: preset === "today" ? "hour" : "day",
				}),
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
	}, [client, groupBy, nodeFilter, preset, projectFilter, range, tz]);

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
	const hasTrend = Boolean(
		daily?.buckets.some((bucket) => bucket.runtime_ms > 0 || bucket.turns > 0),
	);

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

			<div className="lework-page-body">
				<div className="flex flex-wrap items-center gap-2">
					<div className="flex items-center gap-1 rounded-full border border-[var(--lework-control-border)] bg-[var(--lework-surface)] p-1 shadow-[var(--lework-shadow-sm)]">
						{presets.map((item) => (
							<Button
								key={item.key}
								size="sm"
								variant={preset === item.key ? "default" : "ghost"}
								className={
									preset === item.key
										? "rounded-full"
										: "rounded-full text-[var(--lework-text-muted)]"
								}
								onClick={() => setPreset(item.key)}
							>
								{item.label}
							</Button>
						))}
					</div>
					<select
						aria-label="分组"
						className="h-8 rounded-md border border-[var(--lework-control-border)] bg-[var(--lework-surface)] px-2 text-xs text-[var(--lework-text)]"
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
						className="h-8 rounded-md border border-[var(--lework-control-border)] bg-[var(--lework-surface)] px-2 text-xs text-[var(--lework-text)]"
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
						className="h-8 rounded-md border border-[var(--lework-control-border)] bg-[var(--lework-surface)] px-2 text-xs text-[var(--lework-text)]"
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
					<Button
						variant="outline"
						size="sm"
						className="ml-auto"
						onClick={() => void load()}
						disabled={loading}
					>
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
						<SummaryHero summary={summary} />

						<div
							className={cn("grid gap-4", hasTrend && "lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]")}
						>
							{daily && hasTrend ? (
								<DailyTrend
									buckets={preset === "today" ? hourlyBuckets(daily.buckets) : daily.buckets}
									hourly={preset === "today"}
									metric={metric}
									onMetricChange={setMetric}
								/>
							) : null}
							<Ranking
								buckets={summary.buckets}
								groupBy={groupBy}
								nodeNames={nodeNames}
								projectLabels={projectLabels}
							/>
						</div>

						<div className="lework-card overflow-hidden">
							<div className="flex items-center justify-between border-b border-[var(--lework-chat-border)] px-4 py-3">
								<h2 className="lework-card-title">会话</h2>
								<span className="text-xs text-[var(--lework-text-subtle)]">
									{sessions.length} 条 · 按活跃度
								</span>
							</div>
							{sessions.length === 0 ? (
								<p className="px-4 py-6 text-xs text-[var(--lework-text-subtle)]">
									这几天没有产生用量的会话
								</p>
							) : (
								sessions.map((session) => {
									const key = `${session.node_id}/${session.session_id}`;
									const open = openKey === key;
									return (
										<div
											key={key}
											className="border-b border-[var(--lework-chat-border)] last:border-b-0"
										>
											<button
												type="button"
												aria-expanded={open}
												className={cn(
													"flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-[var(--lework-surface-soft)]",
													open && "bg-[var(--lework-surface-soft)]",
												)}
												onClick={() => void openSession(session)}
											>
												<span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-[var(--lework-primary-softer)] text-[var(--lework-primary)]">
													<MessageSquare className="size-4" />
												</span>
												<span className="min-w-0 flex-1">
													<span className="block truncate text-sm font-medium text-[var(--lework-text-strong)]">
														{session.title || session.session_id}
													</span>
													<span className="mt-0.5 block truncate text-[11px] text-[var(--lework-text-subtle)]">
														{nodeNames.get(session.node_id) ?? session.node_id}
														{session.last_turn_at ? ` · ${formatTime(session.last_turn_at)}` : ""}
													</span>
												</span>
												<span className="hidden shrink-0 items-center gap-2 sm:flex">
													<span className="lework-chip lework-chip-neutral tabular-nums">
														{session.turn_count} 轮
													</span>
													<span className="text-xs font-medium tabular-nums text-[var(--lework-text)]">
														{formatDuration(session.runtime_ms)}
													</span>
													<span className="min-w-12 text-right text-xs tabular-nums text-[var(--lework-text-muted)]">
														{session.cost_known ? formatCosts(session.costs) : "—"}
													</span>
												</span>
												<span className="flex shrink-0 flex-col items-end gap-0.5 sm:hidden">
													<span className="text-xs font-medium tabular-nums text-[var(--lework-text)]">
														{formatDuration(session.runtime_ms)}
													</span>
													<span className="text-[11px] text-[var(--lework-text-subtle)]">
														{session.turn_count} 轮
													</span>
												</span>
												<ChevronDown
													className={cn(
														"size-4 shrink-0 text-[var(--lework-text-subtle)] transition-transform",
														open && "rotate-180",
													)}
												/>
											</button>
											{open ? (
												<div className="space-y-3 border-t border-[var(--lework-chat-border)] bg-[var(--lework-surface-soft)] px-4 py-3">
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
														<div className="overflow-x-auto rounded-lg border border-[var(--lework-chat-border)] bg-[var(--lework-surface)]">
															<table className="w-full text-left text-xs">
																<thead className="text-[var(--lework-text-subtle)]">
																	<tr className="border-b border-[var(--lework-chat-border)]">
																		<th className="px-3 py-1.5 font-medium">开始</th>
																		<th className="px-3 py-1.5 font-medium">耗时</th>
																		<th className="px-3 py-1.5 font-medium">模型</th>
																		<th className="px-3 py-1.5 font-medium">tokens</th>
																		<th className="px-3 py-1.5 font-medium">成本</th>
																	</tr>
																</thead>
																<tbody>
																	{turns.map((turn) => (
																		<tr
																			key={turn.turn_id}
																			className="border-t border-[var(--lework-chat-border)] first:border-t-0"
																		>
																			<td className="px-3 py-1.5 whitespace-nowrap">
																				{formatTime(turn.started_at)}
																			</td>
																			<td className="px-3 py-1.5 tabular-nums">
																				{formatDuration(turn.duration_ms)}
																			</td>
																			<td className="px-3 py-1.5">
																				{turn.model_id || "—"}
																				{turn.copied ? (
																					<span className="ml-1 text-[var(--lework-text-subtle)]">
																						复制
																					</span>
																				) : null}
																			</td>
																			<td className="px-3 py-1.5 tabular-nums">
																				{formatTokens(
																					totalInputTokens(
																						turn.input_tokens ?? 0,
																						turn.cache_read_tokens,
																						turn.cache_write_tokens,
																					) + (turn.output_tokens ?? 0),
																				)}
																			</td>
																			<td className="px-3 py-1.5 tabular-nums">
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

function SummaryHero({ summary }: { summary: UsageSummary }) {
	const { totals, known } = summary;
	return (
		<section
			className="relative overflow-hidden rounded-[var(--lework-radius-lg)] border p-5 shadow-[var(--lework-shadow-card)]"
			style={{
				background:
					"linear-gradient(135deg, var(--lework-primary-softer) 0%, var(--lework-surface) 58%)",
				borderColor: "color-mix(in srgb, var(--lework-primary) 22%, var(--lework-control-border))",
			}}
		>
			<div
				aria-hidden
				className="pointer-events-none absolute -right-20 -top-24 size-56 rounded-full bg-[var(--lework-primary)] opacity-10 blur-3xl"
			/>
			<div className="relative flex flex-wrap items-end justify-between gap-6">
				<div>
					<p className="lework-section-title">累计运行</p>
					<p className="mt-1 text-4xl font-semibold tracking-tight tabular-nums text-[var(--lework-text-strong)]">
						{formatDuration(totals.runtime_ms)}
					</p>
					<p className="mt-1.5 text-xs text-[var(--lework-text-muted)]">
						{totals.turns} 轮 · {totals.sessions} 个会话
					</p>
				</div>
				<div className="grid grid-cols-2 gap-x-8 gap-y-3 sm:grid-cols-4">
					<HeroMetric label="成本" value={known.cost ? formatCosts(totals.costs) : "—"} />
					<HeroMetric
						label="输入 tokens"
						value={
							known.tokens
								? formatTokens(
										totalInputTokens(
											totals.input_tokens,
											totals.cache_read_tokens,
											totals.cache_write_tokens,
										),
									)
								: "—"
						}
					/>
					<HeroMetric
						label="输出 tokens"
						value={known.tokens ? formatTokens(totals.output_tokens) : "—"}
					/>
					<HeroMetric
						label="其中缓存读"
						value={known.tokens ? formatTokens(totals.cache_read_tokens) : "—"}
					/>
				</div>
			</div>
		</section>
	);
}

function HeroMetric({ label, value }: { label: string; value: string }) {
	return (
		<div className="min-w-16">
			<p className="text-[11px] text-[var(--lework-text-muted)]">{label}</p>
			<p className="mt-0.5 text-base font-semibold tabular-nums text-[var(--lework-text-strong)]">
				{value}
			</p>
		</div>
	);
}

function DailyTrend({
	buckets,
	hourly,
	metric,
	onMetricChange,
}: {
	buckets: UsageBucket[];
	hourly: boolean;
	metric: TrendMetric;
	onMetricChange: (metric: TrendMetric) => void;
}) {
	const values = buckets.map((bucket) => (metric === "runtime" ? bucket.runtime_ms : bucket.turns));
	const peak = Math.max(...values, 0);
	const metricLabel = metric === "runtime" ? "运行时长" : "轮次";
	const format = (value: number) =>
		metric === "runtime" ? formatDuration(value) : `${Math.round(value)} 轮`;
	const labelFor = hourly ? hourLabel : dayLabel;
	const data = buckets.map((bucket, index) => ({
		label: labelFor(bucket.key),
		value: values[index] ?? 0,
	}));

	return (
		<section className="lework-card p-4">
			<div className="flex flex-wrap items-start justify-between gap-2">
				<div>
					<h2 className="lework-card-title">{hourly ? "每小时趋势" : "每日趋势"}</h2>
					<p className="mt-0.5 text-xs text-[var(--lework-text-subtle)]">峰值 {format(peak)}</p>
				</div>
				<div className="flex items-center gap-1 rounded-full border border-[var(--lework-control-border)] bg-[var(--lework-surface)] p-0.5">
					{trendMetrics.map((item) => (
						<Button
							key={item.key}
							size="sm"
							variant={metric === item.key ? "default" : "ghost"}
							className={cn(
								"h-7 rounded-full px-3",
								metric !== item.key && "text-[var(--lework-text-muted)]",
							)}
							onClick={() => onMetricChange(item.key)}
						>
							{item.label}
						</Button>
					))}
				</div>
			</div>
			<ChartContainer
				config={{ value: { label: metricLabel, color: "var(--lework-primary)" } }}
				className="mt-3 aspect-auto h-56 w-full"
			>
				<AreaChart data={data} margin={{ left: 0, right: 8, top: 8, bottom: 0 }}>
					<defs>
						<linearGradient id="usage-trend-fill" x1="0" y1="0" x2="0" y2="1">
							<stop offset="0%" stopColor="var(--lework-primary)" stopOpacity={0.26} />
							<stop offset="100%" stopColor="var(--lework-primary)" stopOpacity={0.02} />
						</linearGradient>
					</defs>
					<CartesianGrid vertical={false} strokeDasharray="4 4" />
					<XAxis dataKey="label" tickLine={false} axisLine={false} minTickGap={24} tickMargin={8} />
					<YAxis
						tickLine={false}
						axisLine={false}
						width={44}
						allowDecimals={false}
						tickFormatter={(value) =>
							metric === "runtime" ? formatDurationTick(value) : String(Math.round(value))
						}
					/>
					<ChartTooltip
						content={<ChartTooltipContent formatter={(value) => format(Number(value))} />}
					/>
					<Area
						type="monotone"
						dataKey="value"
						name={metricLabel}
						stroke="var(--lework-primary)"
						strokeWidth={2}
						fill="url(#usage-trend-fill)"
					/>
				</AreaChart>
			</ChartContainer>
			<details className="mt-2 text-xs text-[var(--lework-text-muted)]">
				<summary className="cursor-pointer select-none">查看数据</summary>
				<div className="mt-2 overflow-x-auto rounded-lg border border-[var(--lework-chat-border)]">
					<table className="w-full text-left text-xs">
						<thead className="text-[var(--lework-text-subtle)]">
							<tr className="border-b border-[var(--lework-chat-border)]">
								<th className="px-3 py-1.5 font-medium">{hourly ? "时段" : "日期"}</th>
								<th className="px-3 py-1.5 font-medium">运行时长</th>
								<th className="px-3 py-1.5 font-medium">轮次</th>
							</tr>
						</thead>
						<tbody>
							{buckets.map((bucket) => (
								<tr
									key={bucket.key}
									className="border-t border-[var(--lework-chat-border)] first:border-t-0"
								>
									<td className="px-3 py-1.5">{labelFor(bucket.key)}</td>
									<td className="px-3 py-1.5 tabular-nums">{formatDuration(bucket.runtime_ms)}</td>
									<td className="px-3 py-1.5 tabular-nums">{bucket.turns}</td>
								</tr>
							))}
						</tbody>
					</table>
				</div>
			</details>
		</section>
	);
}

function Ranking({
	buckets,
	groupBy,
	nodeNames,
	projectLabels,
}: {
	buckets: UsageBucket[];
	groupBy: GroupBy;
	nodeNames: Map<string, string>;
	projectLabels: Map<string, string>;
}) {
	const total = buckets.reduce((sum, bucket) => sum + bucket.runtime_ms, 0);
	const max = Math.max(...buckets.map((bucket) => bucket.runtime_ms), 1);
	const title = groupBy === "node" ? "节点排行" : groupBy === "model" ? "模型排行" : "项目排行";
	const visible = [...buckets]
		.sort((left, right) => right.runtime_ms - left.runtime_ms)
		.slice(0, 8);
	return (
		<section className="lework-card p-4">
			<div className="flex items-baseline justify-between">
				<h2 className="lework-card-title">{title}</h2>
				<span className="text-xs text-[var(--lework-text-subtle)]">前 {visible.length} 名</span>
			</div>
			{visible.length === 0 ? (
				<p className="mt-4 text-xs text-[var(--lework-text-subtle)]">这段时间没有用量</p>
			) : (
				<div className="mt-4 space-y-3.5">
					{visible.map((bucket) => (
						<div key={bucket.key}>
							<div className="flex items-baseline justify-between gap-3 text-xs">
								<span className="truncate font-medium text-[var(--lework-text)]">
									{bucketLabel(bucket, groupBy, nodeNames, projectLabels)}
								</span>
								<span className="shrink-0 font-semibold tabular-nums text-[var(--lework-text-strong)]">
									{formatDuration(bucket.runtime_ms)}
								</span>
							</div>
							<div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-[var(--lework-surface-soft)]">
								<div
									className="h-full rounded-full"
									style={{
										width: `${Math.max((bucket.runtime_ms / max) * 100, 2)}%`,
										background: barFill,
									}}
								/>
							</div>
							<p className="mt-1 text-[10px] text-[var(--lework-text-subtle)]">
								{sharePercent(bucket.runtime_ms, total)}% · {bucket.turns} 轮 ·{" "}
								{bucket.costs.length > 0 ? formatCosts(bucket.costs) : "—"}
							</p>
						</div>
					))}
				</div>
			)}
		</section>
	);
}

function StatusBlock({ status }: { status: UsageStatus }) {
	return (
		<div className="lework-card overflow-hidden">
			<div className="flex flex-wrap items-center gap-2 border-b border-[var(--lework-chat-border)] px-4 py-3">
				<h2 className="lework-card-title">采集状态</h2>
				<span className="lework-chip lework-chip-neutral">
					{status.leader.idle ? "无 leader" : `leader ${status.leader.owner}`}
				</span>
				{status.data_range.earliest ? (
					<span className="text-xs text-[var(--lework-text-subtle)]">
						数据 {formatTime(status.data_range.earliest)} 起
					</span>
				) : null}
			</div>
			{status.nodes.length === 0 ? (
				<p className="px-4 py-6 text-xs text-[var(--lework-text-subtle)]">没有可见节点</p>
			) : (
				status.nodes.map((node) => (
					<div
						key={node.node_id}
						className="flex flex-wrap items-center gap-3 border-b border-[var(--lework-chat-border)] px-4 py-2.5 text-xs last:border-b-0"
					>
						<span className="min-w-24 flex-1 truncate font-medium">{node.name}</span>
						<span
							className={
								node.online ? "lework-chip lework-chip-online" : "lework-chip lework-chip-neutral"
							}
						>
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
