"use client";

import type { Schedule } from "@lework/api";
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
import { useCallback, useEffect, useState } from "react";
import { useControlApi } from "../../context";
import { formatRelativeTime } from "../../sidebar/model";
import {
	cadenceLabel,
	lastRunLabel,
	runErrorLabel,
	type ScheduleDraft,
	toScheduleInput,
	toSchedulePatch,
	validateScheduleDraft,
} from "./schedule-model";

export interface ScheduleSectionProps {
	projectKey: string;
	online: boolean;
	onOpenSession: (nodeID: string, sessionID: string) => void;
}

const WEEKDAYS = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];

/** defaultTimezone 取浏览器时区，无法获取时退回控制面默认值。 */
function defaultTimezone(): string {
	return Intl.DateTimeFormat().resolvedOptions().timeZone || "Asia/Shanghai";
}

function emptyDraft(): ScheduleDraft {
	return {
		name: "",
		instruction: "",
		cadence: "daily",
		daysOfWeek: [],
		hour: 21,
		minute: 0,
		intervalMinutes: 60,
		timezone: defaultTimezone(),
		notifyMode: "always",
		notifyKeyword: "",
		enabled: true,
	};
}

function draftFromSchedule(schedule: Schedule): ScheduleDraft {
	return {
		name: schedule.name,
		instruction: schedule.instruction,
		cadence: schedule.cadence,
		daysOfWeek: [...schedule.days_of_week],
		hour: schedule.hour,
		minute: schedule.minute,
		intervalMinutes: schedule.interval_minutes || 60,
		timezone: schedule.timezone,
		notifyMode: schedule.notify_mode,
		notifyKeyword: schedule.notify_keyword,
		enabled: schedule.enabled,
	};
}

/** numberValue 让数字输入框清空时不会把 NaN 写进表单。 */
function numberValue(value: string, fallback: number): number {
	const parsed = Number(value);
	return Number.isFinite(parsed) ? parsed : fallback;
}

/**
 * ScheduleSection 展示并维护一个项目的定时计划。
 *
 * 计划状态以控制面为准，这里只在每次变更后重新拉取列表，不维护第二份计时器。
 */
export function ScheduleSection({
	projectKey,
	online,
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
	const [draft, setDraft] = useState<ScheduleDraft>(emptyDraft);
	const [dialogError, setDialogError] = useState<string | null>(null);
	const [saving, setSaving] = useState(false);
	const [deleting, setDeleting] = useState<Schedule | null>(null);

	const load = useCallback(async () => {
		try {
			const all = await client.listSchedules();
			setSchedules(all.filter((item) => item.project_key === projectKey));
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

	const openCreate = () => {
		setDraft(emptyDraft());
		setDialogError(null);
		setDialog({ kind: "create" });
	};

	const openEdit = (schedule: Schedule) => {
		setDraft(draftFromSchedule(schedule));
		setDialogError(null);
		setDialog({ kind: "edit", schedule });
	};

	const submit = async () => {
		if (!dialog || saving) return;
		const message = validateScheduleDraft(draft);
		if (message) {
			setDialogError(message);
			return;
		}
		setSaving(true);
		setDialogError(null);
		setActionError(null);
		try {
			if (dialog.kind === "create") {
				await client.createSchedule(toScheduleInput(draft, projectKey));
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
			const result = await client.runSchedule(schedule.id);
			if (result.status === "sent") {
				// 节点或会话缺失时打开页面只会得到空白会话，宁可留在列表并说明原因。
				if (result.node_id && result.session_id) {
					onOpenSession(result.node_id, result.session_id);
				} else {
					setActionError("已触发，但没有返回会话");
				}
			} else if (result.status === "pending") {
				setActionError("已排队");
			} else if (result.status === "skipped") {
				setActionError(result.error ? `已跳过：${runErrorLabel(result.error)}` : "已跳过");
			} else {
				setActionError(result.error || "执行失败");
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
				<Button size="sm" variant="outline" onClick={openCreate}>
					新建
				</Button>
			</div>
			{online ? null : <p className="text-xs text-[var(--lework-text-subtle)]">没有在线节点</p>}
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
							<span className="min-w-24 flex-1 truncate text-xs font-medium">{schedule.name}</span>
							<span className="shrink-0 text-xs text-[var(--lework-text-muted)]">
								{cadenceLabel(schedule)}
							</span>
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
								disabled={!online || busy === schedule.id}
								onClick={() => void run(schedule)}
							>
								立即运行
							</Button>
							<Button size="sm" variant="ghost" onClick={() => openEdit(schedule)}>
								编辑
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
		</section>
	);
}
