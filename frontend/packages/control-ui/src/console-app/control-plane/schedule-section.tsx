"use client";

import type { ProjectSummary, Schedule, ScheduleRun } from "@lework/api";
import {
	cadenceLabel,
	emptyScheduleDraft,
	lastRunLabel,
	runErrorLabel,
	runOutcome,
	runStatusLabel,
	type ScheduleDraft,
	scheduleDraftFrom,
	toScheduleInput,
	toSchedulePatch,
	triggerLabel,
	validateScheduleDraft,
} from "@lework/schedule-model";
import { Button } from "@lework/ui/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@lework/ui/components/ui/dialog";
import { Input } from "@lework/ui/components/ui/input";
import { Textarea } from "@lework/ui/components/ui/textarea";
import { useCallback, useEffect, useMemo, useState } from "react";
import { useControlApi } from "../../context";
import { formatRelativeTime } from "../../sidebar/model";

export interface ScheduleSectionProps {
	/** 不传时是汇总模式：显示全部项目并允许选择项目新建。 */
	projectKey?: string;
	/** 汇总模式的项目名称与新建选择；项目页不需要。 */
	projects?: ProjectSummary[];
	/** 项目页：当前项目主节点是否在线；汇总模式按 projects[].nodes 判断。 */
	online?: boolean;
	/** 项目页：当前项目已归档时暂停新建与立即运行。 */
	archived?: boolean;
	onOpenSession: (nodeID: string, sessionID: string) => void;
}

const WEEKDAYS = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];

/** defaultTimezone 取浏览器时区，无法获取时退回控制面默认值。 */
function defaultTimezone(): string {
	return Intl.DateTimeFormat().resolvedOptions().timeZone || "Asia/Shanghai";
}

/** numberValue 让数字输入框清空时不会把 NaN 写进表单。 */
function numberValue(value: string, fallback: number): number {
	const parsed = Number(value);
	return Number.isFinite(parsed) ? parsed : fallback;
}

/** runTime 把触发时间压成列表里够用的一行。 */
function runTime(value: string): string {
	const at = new Date(value);
	if (Number.isNaN(at.getTime())) return "";
	return at.toLocaleString("zh-CN", {
		month: "numeric",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
	});
}

interface HistoryState {
	schedule: Schedule;
	runs: ScheduleRun[];
	loading: boolean;
	error: string | null;
}

/**
 * ScheduleSection 展示并维护定时计划。
 *
 * 项目页传 projectKey 只看本项目；不传时作为「定时任务」汇总页的主体，
 * 显示全部计划并允许选择项目新建。计划状态以控制面为准，每次变更后重拉，
 * 不在客户端维护第二份计时器。
 */
export function ScheduleSection({
	projectKey,
	projects,
	online,
	archived,
	onOpenSession,
}: ScheduleSectionProps): React.ReactElement {
	const { client } = useControlApi();
	const [schedules, setSchedules] = useState<Schedule[]>([]);
	const [loading, setLoading] = useState(true);
	const [loadError, setLoadError] = useState<string | null>(null);
	const [actionError, setActionError] = useState<string | null>(null);
	const [busy, setBusy] = useState<string | null>(null);
	const [dialog, setDialog] = useState<{ kind: "create" | "edit"; schedule?: Schedule } | null>(
		null,
	);
	const [draft, setDraft] = useState<ScheduleDraft>(() => emptyScheduleDraft(defaultTimezone()));
	const [selectedProject, setSelectedProject] = useState("");
	const [dialogError, setDialogError] = useState<string | null>(null);
	const [saving, setSaving] = useState(false);
	const [deleting, setDeleting] = useState<Schedule | null>(null);
	const [history, setHistory] = useState<HistoryState | null>(null);

	const aggregate = !projectKey;

	const load = useCallback(async () => {
		try {
			const all = await client.listSchedules();
			setSchedules(projectKey ? all.filter((item) => item.project_key === projectKey) : all);
			setLoadError(null);
		} catch (caught) {
			setLoadError(caught instanceof Error ? caught.message : "无法加载计划");
		} finally {
			setLoading(false);
		}
	}, [client, projectKey]);

	useEffect(() => {
		void load();
	}, [load]);

	const projectLabels = useMemo(
		() => new Map((projects ?? []).map((item) => [item.key, item.alias || item.canonical])),
		[projects],
	);
	const projectOnline = useMemo(
		() => new Map((projects ?? []).map((item) => [item.key, item.nodes.some((n) => n.online)])),
		[projects],
	);
	const projectArchived = useMemo(
		() => new Map((projects ?? []).map((item) => [item.key, Boolean(item.archived)])),
		[projects],
	);

	const onlineOf = (schedule: Schedule): boolean =>
		aggregate ? (projectOnline.get(schedule.project_key) ?? false) : Boolean(online);
	const archivedOf = (schedule: Schedule): boolean =>
		aggregate ? (projectArchived.get(schedule.project_key) ?? false) : Boolean(archived);

	const openCreate = () => {
		setDraft(emptyScheduleDraft(defaultTimezone()));
		setDialogError(null);
		const activeProjects = (projects ?? []).filter((item) => !item.archived);
		setSelectedProject(
			aggregate ? (activeProjects.length === 1 ? (activeProjects[0]?.key ?? "") : "") : "",
		);
		setDialog({ kind: "create" });
	};

	const openEdit = (schedule: Schedule) => {
		setDraft(scheduleDraftFrom(schedule));
		setDialogError(null);
		setDialog({ kind: "edit", schedule });
	};

	const openHistory = async (schedule: Schedule) => {
		setHistory({ schedule, runs: [], loading: true, error: null });
		try {
			const runs = await client.listScheduleRuns(schedule.id, 20);
			setHistory({ schedule, runs, loading: false, error: null });
		} catch (caught) {
			setHistory({
				schedule,
				runs: [],
				loading: false,
				error: caught instanceof Error ? caught.message : "无法加载执行记录",
			});
		}
	};

	const submit = async () => {
		if (!dialog || saving) return;
		const message = validateScheduleDraft(draft);
		if (message) {
			setDialogError(message);
			return;
		}
		const targetProject = projectKey || selectedProject;
		if (dialog.kind === "create" && !targetProject) {
			setDialogError("请选择项目");
			return;
		}
		if (dialog.kind === "create" && projectArchived.get(targetProject)) {
			setDialogError("已归档项目不能新建计划，请先取消归档");
			return;
		}
		setSaving(true);
		setDialogError(null);
		setActionError(null);
		try {
			if (dialog.kind === "create") {
				await client.createSchedule(toScheduleInput(draft, targetProject));
			} else if (dialog.schedule) {
				await client.updateSchedule(dialog.schedule.id, toSchedulePatch(draft));
			}
			setDialog(null);
			await load();
		} catch (caught) {
			setDialogError(caught instanceof Error ? caught.message : "无法保存计划");
		} finally {
			setSaving(false);
		}
	};

	const toggle = async (schedule: Schedule, enabled: boolean) => {
		setBusy(schedule.id);
		setActionError(null);
		try {
			await client.updateSchedule(schedule.id, { enabled });
			await load();
		} catch (caught) {
			setActionError(caught instanceof Error ? caught.message : "无法更新计划");
		} finally {
			setBusy(null);
		}
	};

	const run = async (schedule: Schedule) => {
		setBusy(schedule.id);
		setActionError(null);
		try {
			const outcome = runOutcome(await client.runSchedule(schedule.id));
			if (outcome.open) {
				onOpenSession(outcome.open.nodeID, outcome.open.sessionID);
			} else if (outcome.message) {
				setActionError(outcome.message);
			}
			await load();
		} catch (caught) {
			setActionError(caught instanceof Error ? caught.message : "无法运行计划");
		} finally {
			setBusy(null);
		}
	};

	const confirmDelete = async () => {
		if (!deleting || busy) return;
		setBusy(deleting.id);
		setActionError(null);
		try {
			await client.deleteSchedule(deleting.id);
			setDeleting(null);
			await load();
		} catch (caught) {
			setDialogError(caught instanceof Error ? caught.message : "无法删除计划");
		} finally {
			setBusy(null);
		}
	};

	return (
		<section className="space-y-2">
			<div className="flex items-center justify-between">
				<h2 className="lework-section-title">计划</h2>
				<Button size="sm" variant="outline" disabled={!aggregate && archived} onClick={openCreate}>
					新建
				</Button>
			</div>
			{aggregate ? null : online ? null : (
				<p className="text-xs text-[var(--lework-text-subtle)]">没有在线节点</p>
			)}
			{!aggregate && archived ? (
				<p className="text-xs text-[var(--lework-text-subtle)]">
					项目已归档，计划到期会自动跳过，取消归档后恢复；归档期间不能新建或立即运行。
				</p>
			) : null}
			{actionError ? (
				<p
					role="alert"
					className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
				>
					{actionError}
				</p>
			) : null}
			{loading ? (
				<p className="text-xs text-[var(--lework-text-subtle)]">正在加载计划…</p>
			) : loadError ? (
				<p
					role="alert"
					className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
				>
					{loadError}
				</p>
			) : schedules.length === 0 ? (
				<p className="text-xs text-[var(--lework-text-subtle)]">还没有计划</p>
			) : (
				<div className="lework-card overflow-hidden">
					{schedules.map((schedule) => (
						<div
							key={schedule.id}
							className="flex flex-wrap items-center gap-2 border-b px-2 py-1.5 last:border-b-0"
						>
							<button
								type="button"
								className="min-w-24 flex-1 truncate text-left text-xs font-medium hover:underline"
								onClick={() => openEdit(schedule)}
							>
								{schedule.name}
							</button>
							{aggregate ? (
								<span className="shrink-0 text-xs text-[var(--lework-text-muted)]">
									{projectLabels.get(schedule.project_key) ?? schedule.project_key}
								</span>
							) : null}
							<span className="shrink-0 text-xs text-[var(--lework-text-muted)]">
								{cadenceLabel(schedule)}
							</span>
							{schedule.enabled && schedule.next_run_at ? (
								<span className="shrink-0 text-xs text-[var(--lework-text-subtle)]">
									下次 {runTime(schedule.next_run_at)}
								</span>
							) : null}
							<span className="shrink-0 text-xs text-[var(--lework-text-subtle)]">
								{lastRunLabel(schedule.last_run ?? undefined)}
								{schedule.last_run?.at ? (
									<span className="ml-1">{formatRelativeTime(schedule.last_run.at)}</span>
								) : null}
							</span>
							<label className="flex shrink-0 items-center gap-1 text-xs">
								<input
									type="checkbox"
									aria-label={`启用 ${schedule.name}`}
									checked={schedule.enabled}
									disabled={busy === schedule.id}
									onChange={(event) => void toggle(schedule, event.target.checked)}
								/>
								<span className="text-[var(--lework-text-muted)]">启用</span>
							</label>
							<Button
								size="sm"
								variant="outline"
								disabled={!onlineOf(schedule) || archivedOf(schedule) || busy === schedule.id}
								onClick={() => void run(schedule)}
							>
								立即运行
							</Button>
							<Button size="sm" variant="ghost" onClick={() => openEdit(schedule)}>
								编辑
							</Button>
							<Button size="sm" variant="ghost" onClick={() => void openHistory(schedule)}>
								历史
							</Button>
							<Button
								size="sm"
								variant="ghost"
								onClick={() => {
									setDialogError(null);
									setDeleting(schedule);
								}}
							>
								删除
							</Button>
						</div>
					))}
				</div>
			)}

			<Dialog
				open={dialog !== null}
				onOpenChange={(open) => {
					if (!open) setDialog(null);
				}}
			>
				<DialogContent className="max-w-md">
					<DialogHeader>
						<DialogTitle>{dialog?.kind === "edit" ? "编辑计划" : "新建计划"}</DialogTitle>
					</DialogHeader>
					<div className="space-y-3">
						{aggregate ? (
							<label htmlFor="schedule-project" className="block space-y-1">
								<span className="text-xs text-[var(--lework-text-muted)]">项目</span>
								<select
									id="schedule-project"
									aria-label="项目"
									className="lework-select w-full"
									value={selectedProject}
									disabled={saving}
									onChange={(event) => setSelectedProject(event.target.value)}
								>
									<option value="">选择项目</option>
									{(projects ?? []).map((project) => (
										<option key={project.key} value={project.key} disabled={project.archived}>
											{project.alias || project.canonical}
											{project.archived ? "（已归档）" : ""}
										</option>
									))}
								</select>
							</label>
						) : null}
						<label htmlFor="schedule-name" className="block space-y-1">
							<span className="text-xs text-[var(--lework-text-muted)]">名称</span>
							<Input
								id="schedule-name"
								aria-label="名称"
								value={draft.name}
								disabled={saving}
								onChange={(event) => setDraft({ ...draft, name: event.target.value })}
							/>
						</label>
						<label htmlFor="schedule-instruction" className="block space-y-1">
							<span className="text-xs text-[var(--lework-text-muted)]">Prompt</span>
							<Textarea
								id="schedule-instruction"
								aria-label="Prompt"
								value={draft.instruction}
								disabled={saving}
								onChange={(event) => setDraft({ ...draft, instruction: event.target.value })}
							/>
							<span className="block text-xs text-[var(--lework-text-subtle)]">
								到点会在项目里新开/复用一条会话执行这段内容。
							</span>
						</label>
						<label className="block space-y-1">
							<span className="text-xs text-[var(--lework-text-muted)]">频率</span>
							<select
								aria-label="频率"
								className="lework-select w-full"
								value={draft.cadence}
								disabled={saving}
								onChange={(event) => {
									const next = event.target.value;
									setDraft({
										...draft,
										cadence: next === "weekly" || next === "interval" ? next : "daily",
									});
								}}
							>
								<option value="daily">每天</option>
								<option value="weekly">每周</option>
								<option value="interval">每隔</option>
							</select>
						</label>
						{draft.cadence === "weekly" ? (
							<fieldset className="space-y-1">
								<legend className="text-xs text-[var(--lework-text-muted)]">星期</legend>
								<div className="flex flex-wrap gap-2">
									{WEEKDAYS.map((label, day) => (
										<label key={label} className="flex items-center gap-1 text-xs">
											<input
												type="checkbox"
												aria-label={label}
												checked={draft.daysOfWeek.includes(day)}
												disabled={saving}
												onChange={(event) => {
													const next = event.target.checked
														? [...draft.daysOfWeek, day]
														: draft.daysOfWeek.filter((item) => item !== day);
													setDraft({ ...draft, daysOfWeek: next });
												}}
											/>
											<span>{label}</span>
										</label>
									))}
								</div>
							</fieldset>
						) : null}
						{draft.cadence === "interval" ? (
							<label htmlFor="schedule-interval" className="block space-y-1">
								<span className="text-xs text-[var(--lework-text-muted)]">间隔（分钟）</span>
								<Input
									id="schedule-interval"
									aria-label="间隔（分钟）"
									type="number"
									min={5}
									max={10080}
									value={draft.intervalMinutes}
									disabled={saving}
									onChange={(event) =>
										setDraft({
											...draft,
											intervalMinutes: numberValue(event.target.value, draft.intervalMinutes),
										})
									}
								/>
							</label>
						) : (
							<div className="flex gap-2">
								<label htmlFor="schedule-hour" className="block flex-1 space-y-1">
									<span className="text-xs text-[var(--lework-text-muted)]">小时</span>
									<Input
										id="schedule-hour"
										aria-label="小时"
										type="number"
										min={0}
										max={23}
										value={draft.hour}
										disabled={saving}
										onChange={(event) =>
											setDraft({ ...draft, hour: numberValue(event.target.value, draft.hour) })
										}
									/>
								</label>
								<label htmlFor="schedule-minute" className="block flex-1 space-y-1">
									<span className="text-xs text-[var(--lework-text-muted)]">分钟</span>
									<Input
										id="schedule-minute"
										aria-label="分钟"
										type="number"
										min={0}
										max={59}
										value={draft.minute}
										disabled={saving}
										onChange={(event) =>
											setDraft({ ...draft, minute: numberValue(event.target.value, draft.minute) })
										}
									/>
								</label>
							</div>
						)}
						<label htmlFor="schedule-timezone" className="block space-y-1">
							<span className="text-xs text-[var(--lework-text-muted)]">时区</span>
							<Input
								id="schedule-timezone"
								aria-label="时区"
								value={draft.timezone}
								disabled={saving}
								onChange={(event) => setDraft({ ...draft, timezone: event.target.value })}
							/>
						</label>
						<label className="block space-y-1">
							<span className="text-xs text-[var(--lework-text-muted)]">推送方式</span>
							<select
								aria-label="推送方式"
								className="lework-select w-full"
								value={draft.notifyMode}
								disabled={saving}
								onChange={(event) =>
									setDraft({
										...draft,
										notifyMode: event.target.value === "keyword" ? "keyword" : "always",
									})
								}
							>
								<option value="always">总是</option>
								<option value="keyword">关键词</option>
							</select>
						</label>
						{draft.notifyMode === "keyword" ? (
							<label htmlFor="schedule-keyword" className="block space-y-1">
								<span className="text-xs text-[var(--lework-text-muted)]">关键词</span>
								<Input
									id="schedule-keyword"
									aria-label="关键词"
									value={draft.notifyKeyword}
									disabled={saving}
									onChange={(event) => setDraft({ ...draft, notifyKeyword: event.target.value })}
								/>
								<span className="block text-xs text-[var(--lework-text-subtle)]">
									agent 的回复包含这个词才推送；不包含就静默。
								</span>
							</label>
						) : null}
						{dialogError ? (
							<p
								role="alert"
								className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
							>
								{dialogError}
							</p>
						) : null}
					</div>
					<DialogFooter>
						<Button
							type="button"
							variant="outline"
							onClick={() => setDialog(null)}
							disabled={saving}
						>
							取消
						</Button>
						<Button type="button" onClick={() => void submit()} disabled={saving}>
							保存
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>

			<Dialog
				open={deleting !== null}
				onOpenChange={(open) => {
					if (!open) setDeleting(null);
				}}
			>
				<DialogContent className="max-w-sm">
					<DialogHeader>
						<DialogTitle>删除计划</DialogTitle>
					</DialogHeader>
					<p className="text-xs text-[var(--lework-text-muted)]">
						确定删除「{deleting?.name ?? ""}」？删除后无法恢复。
					</p>
					{dialogError ? (
						<p
							role="alert"
							className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
						>
							{dialogError}
						</p>
					) : null}
					<DialogFooter>
						<Button
							type="button"
							variant="outline"
							onClick={() => setDeleting(null)}
							disabled={busy !== null}
						>
							取消
						</Button>
						<Button
							type="button"
							variant="destructive"
							onClick={() => void confirmDelete()}
							disabled={busy !== null}
						>
							删除
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>

			<Dialog
				open={history !== null}
				onOpenChange={(open) => {
					if (!open) setHistory(null);
				}}
			>
				<DialogContent className="max-w-md">
					<DialogHeader>
						<DialogTitle>执行记录</DialogTitle>
					</DialogHeader>
					<p className="text-xs text-[var(--lework-text-muted)]">{history?.schedule.name}</p>
					{history?.loading ? (
						<p className="text-xs text-[var(--lework-text-subtle)]">正在加载执行记录…</p>
					) : history?.error ? (
						<p
							role="alert"
							className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
						>
							{history.error}
						</p>
					) : history && history.runs.length === 0 ? (
						<p className="text-xs text-[var(--lework-text-subtle)]">还没有执行记录</p>
					) : (
						<ul className="max-h-80 space-y-2 overflow-y-auto">
							{(history?.runs ?? []).map((run, index) => (
								<li
									key={run.id ?? `${run.at}-${index}`}
									className="flex items-start justify-between gap-2 border-b pb-2 text-xs last:border-b-0"
								>
									<div className="space-y-0.5">
										<p className="text-[var(--lework-text-muted)]">
											<span className="font-medium text-[var(--lework-text)]">
												{runStatusLabel(run.status)}
											</span>
											{triggerLabel(run.trigger) ? ` · ${triggerLabel(run.trigger)}` : ""}
											{runTime(run.at) ? ` · ${runTime(run.at)}` : ""}
										</p>
										{run.error ? (
											<p className="text-[var(--lework-text-subtle)]">{runErrorLabel(run.error)}</p>
										) : null}
									</div>
									{run.status === "sent" && run.node_id && run.session_id ? (
										<Button
											size="sm"
											variant="ghost"
											onClick={() => {
												setHistory(null);
												onOpenSession(run.node_id ?? "", run.session_id ?? "");
											}}
										>
											打开会话
										</Button>
									) : null}
								</li>
							))}
						</ul>
					)}
				</DialogContent>
			</Dialog>
		</section>
	);
}
