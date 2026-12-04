import type { Schedule, ScheduleCadence, ScheduleInput, ScheduleNotifyMode, ScheduleRun } from "@lework/api";

export type ScheduleDraft = {
	name: string;
	instruction: string;
	cadence: ScheduleCadence;
	daysOfWeek: number[];
	hour: number;
	minute: number;
	intervalMinutes: number;
	timezone: string;
	notifyMode: ScheduleNotifyMode;
	notifyKeyword: string;
	enabled: boolean;
};

const WEEKDAYS = ["日", "一", "二", "三", "四", "五", "六"];

function pad2(n: number): string {
	return String(n).padStart(2, "0");
}

function sortedDays(days: readonly number[]): number[] {
	return [...new Set(days)].filter((d) => d >= 0 && d <= 6).sort((a, b) => a - b);
}

/** cadenceLabel 把频率与时间拼成一句人话，供列表与详情直接展示。 */
export function cadenceLabel(s: Schedule): string {
	if (s.cadence === "interval") {
		return s.interval_minutes % 60 === 0
			? `每 ${s.interval_minutes / 60} 小时`
			: `每 ${s.interval_minutes} 分钟`;
	}
	const time = `${pad2(s.hour)}:${pad2(s.minute)}`;
	if (s.cadence === "daily") {
		return `每天 ${time}`;
	}
	const days = sortedDays(s.days_of_week);
	const names = days.map((d) => WEEKDAYS[d]).join("、");
	return `每周${names || "（未选择）"} ${time}`;
}

/** runErrorLabel 把后端「错误码: 文案」压成给人看的一句。 */
export function runErrorLabel(error: string): string {
	const trimmed = error.trim();
	if (!trimmed) {
		return "";
	}
	const colon = trimmed.indexOf(":");
	const code = colon >= 0 ? trimmed.slice(0, colon).trim() : trimmed;
	switch (code) {
		case "no_target":
			return "无在线节点";
		case "overdue":
			return "已过期";
		default:
			return trimmed;
	}
}

/** lastRunLabel 只描述最近一次执行结果，时间由界面另行展示。 */
export function lastRunLabel(run?: ScheduleRun): string {
	if (!run) {
		return "尚未运行";
	}
	switch (run.status) {
		case "sent":
			return "已触发";
		case "failed":
			return run.error ? `失败：${run.error}` : "失败";
		case "skipped":
			return run.error ? `已跳过：${runErrorLabel(run.error)}` : "已跳过";
		case "pending":
			return "排队中";
	}
}

/** validateScheduleDraft 与后端校验保持一致，返回第一处错误的中文提示。 */
export function validateScheduleDraft(d: ScheduleDraft): string | null {
	const name = d.name.trim();
	if (!name) {
		return "请填写计划名称";
	}
	if ([...name].length > 100) {
		return "计划名称不能超过 100 个字符";
	}
	if (!d.instruction.trim()) {
		return "请填写执行指令";
	}
	if (d.cadence === "weekly" && sortedDays(d.daysOfWeek).length === 0) {
		return "请至少选择一个星期";
	}
	if (
		d.cadence === "interval" &&
		(!Number.isInteger(d.intervalMinutes) || d.intervalMinutes < 5 || d.intervalMinutes > 10080)
	) {
		return "间隔必须在 5-10080 分钟之间";
	}
	if (!Number.isInteger(d.hour) || d.hour < 0 || d.hour > 23) {
		return "小时必须在 0-23 之间";
	}
	if (!Number.isInteger(d.minute) || d.minute < 0 || d.minute > 59) {
		return "分钟必须在 0-59 之间";
	}
	if (d.notifyMode === "keyword" && !d.notifyKeyword.trim()) {
		return "关键词模式必须填写关键词";
	}
	return null;
}

/** toScheduleInput 产出可直接提交给控制面的负载，不改动表单原对象。 */
export function toScheduleInput(d: ScheduleDraft, projectKey: string): ScheduleInput {
	return { project_key: projectKey, ...toSchedulePatch(d) };
}

/** toSchedulePatch 与新建共用字段；interval 只保留间隔，其余频率清空间隔。 */
export function toSchedulePatch(d: ScheduleDraft): Omit<ScheduleInput, "project_key"> {
	const interval = d.cadence === "interval";
	return {
		name: d.name.trim(),
		instruction: d.instruction.trim(),
		timezone: d.timezone.trim(),
		cadence: d.cadence,
		days_of_week: d.cadence === "weekly" ? sortedDays(d.daysOfWeek) : [],
		hour: interval ? 0 : d.hour,
		minute: interval ? 0 : d.minute,
		interval_minutes: interval ? d.intervalMinutes : 0,
		enabled: d.enabled,
		notify_mode: d.notifyMode,
		notify_keyword: d.notifyMode === "keyword" ? d.notifyKeyword.trim() : "",
	};
}
