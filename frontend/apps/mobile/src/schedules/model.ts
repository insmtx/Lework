import type {
	Schedule,
	ScheduleCadence,
	ScheduleInput,
	ScheduleNotifyMode,
	ScheduleRun,
} from "@lework/api";

const WEEKDAYS = ["日", "一", "二", "三", "四", "五", "六"];

export type ScheduleDraft = {
	name: string;
	instruction: string;
	cadence: ScheduleCadence;
	daysOfWeek: number[];
	hour: string;
	minute: string;
	intervalMinutes: string;
	timezone: string;
	notifyMode: ScheduleNotifyMode;
	notifyKeyword: string;
	enabled: boolean;
};

/** deviceTimeZone 取设备时区给新建计划兜底；拿不到时退回 UTC。 */
export function deviceTimeZone(): string {
	try {
		return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
	} catch {
		return "UTC";
	}
}

/** emptyScheduleDraft 给新建表单一组能直接保存的默认值。 */
export function emptyScheduleDraft(timezone = deviceTimeZone()): ScheduleDraft {
	return {
		name: "",
		instruction: "",
		cadence: "daily",
		daysOfWeek: [],
		hour: "09",
		minute: "00",
		intervalMinutes: "60",
		timezone,
		notifyMode: "always",
		notifyKeyword: "",
		enabled: true,
	};
}

/** scheduleDraftFrom 把已有计划回填到移动端表单（时分是字符串）。 */
export function scheduleDraftFrom(schedule: Schedule): ScheduleDraft {
	return {
		name: schedule.name,
		instruction: schedule.instruction,
		cadence: schedule.cadence,
		daysOfWeek: [...schedule.days_of_week],
		hour: pad2(schedule.hour),
		minute: pad2(schedule.minute),
		intervalMinutes: String(schedule.interval_minutes || 60),
		timezone: schedule.timezone,
		notifyMode: schedule.notify_mode,
		notifyKeyword: schedule.notify_keyword,
		enabled: schedule.enabled,
	};
}

function pad2(value: number): string {
	return String(value).padStart(2, "0");
}

/** projectSchedules 只保留当前项目的计划；接口返回的是用户全部计划。 */
export function projectSchedules(all: readonly Schedule[], projectKey: string): Schedule[] {
	return all.filter((item) => item.project_key === projectKey);
}

/** scheduleCadenceLabel 与网页版一致：每周几 + 时分是计划自身时区，不换算。 */
export function scheduleCadenceLabel(schedule: Schedule): string {
	if (schedule.cadence === "interval") {
		const minutes = schedule.interval_minutes;
		return minutes % 60 === 0 ? `每 ${minutes / 60} 小时` : `每 ${minutes} 分钟`;
	}
	const time = `${pad2(schedule.hour)}:${pad2(schedule.minute)}`;
	if (schedule.cadence === "daily") {
		return `每天 ${time}`;
	}
	const days = [...new Set(schedule.days_of_week)]
		.filter((day) => day >= 0 && day <= 6)
		.sort((a, b) => a - b);
	const names = days.map((day) => WEEKDAYS[day]).join("、");
	return `每周${names || "（未选择）"} ${time}`;
}

/** scheduleRunErrorLabel 把后端「错误码: 文案」压成给人看的一句。 */
export function scheduleRunErrorLabel(error: string): string {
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

/** scheduleRunLabel 只描述最近一次执行结果，时间由界面另行展示。 */
export function scheduleRunLabel(run?: ScheduleRun): string {
	if (!run) {
		return "尚未运行";
	}
	switch (run.status) {
		case "sent":
			return "已触发";
		case "failed":
			return run.error ? `失败：${run.error}` : "失败";
		case "skipped":
			return run.error ? `已跳过：${scheduleRunErrorLabel(run.error)}` : "已跳过";
		case "pending":
			return "排队中";
	}
}

/** scheduleRunOutcome 把立即运行的结果翻译成「打开会话」或一句提示。 */
export function scheduleRunOutcome(run: ScheduleRun): {
	open?: { nodeID: string; sessionID: string };
	message?: string;
} {
	if (run.status === "sent") {
		if (run.node_id && run.session_id) {
			return { open: { nodeID: run.node_id, sessionID: run.session_id } };
		}
		return { message: "已触发，但没有返回会话" };
	}
	if (run.status === "pending") {
		return { message: "已排队" };
	}
	if (run.status === "skipped") {
		return { message: run.error ? `已跳过：${scheduleRunErrorLabel(run.error)}` : "已跳过" };
	}
	return { message: run.error || "执行失败" };
}

function sortedDays(days: readonly number[]): number[] {
	return [...new Set(days)].filter((day) => day >= 0 && day <= 6).sort((a, b) => a - b);
}

/** parsePart 把两位以内的数字输入收敛成 0..max 的整数，非法输入返回 null。 */
function parsePart(raw: string, max: number): number | null {
	const trimmed = raw.trim();
	if (!/^\d+$/.test(trimmed)) {
		return null;
	}
	const value = Number(trimmed);
	return value >= 0 && value <= max ? value : null;
}

/** validateScheduleDraft 与控制面校验保持一致，返回第一处错误的中文提示。 */
export function validateScheduleDraft(draft: ScheduleDraft): string | null {
	const name = draft.name.trim();
	if (!name) {
		return "请填写计划名称";
	}
	if ([...name].length > 100) {
		return "计划名称不能超过 100 个字符";
	}
	if (!draft.instruction.trim()) {
		return "请填写执行指令";
	}
	if (draft.cadence === "weekly" && sortedDays(draft.daysOfWeek).length === 0) {
		return "请至少选择一个星期";
	}
	if (draft.cadence === "interval") {
		const minutes = parsePart(draft.intervalMinutes, 10080);
		if (minutes === null || minutes < 5) {
			return "间隔必须在 5-10080 分钟之间";
		}
	}
	if (parsePart(draft.hour, 23) === null) {
		return "小时必须在 0-23 之间";
	}
	if (parsePart(draft.minute, 59) === null) {
		return "分钟必须在 0-59 之间";
	}
	if (draft.notifyMode === "keyword" && !draft.notifyKeyword.trim()) {
		return "关键词模式必须填写关键词";
	}
	return null;
}

/** toScheduleInput 产出可直接提交给控制面的负载，不改动表单原对象。 */
export function toScheduleInput(draft: ScheduleDraft, projectKey: string): ScheduleInput {
	return { project_key: projectKey, ...payloadFromDraft(draft) };
}

/** toScheduleUpdate 与新建共用字段，但 PATCH 不需要重复项目键。 */
export function toScheduleUpdate(draft: ScheduleDraft): Omit<ScheduleInput, "project_key"> {
	return payloadFromDraft(draft);
}

function payloadFromDraft(draft: ScheduleDraft): Omit<ScheduleInput, "project_key"> {
	const interval = draft.cadence === "interval";
	return {
		name: draft.name.trim(),
		instruction: draft.instruction.trim(),
		timezone: draft.timezone.trim(),
		cadence: draft.cadence,
		days_of_week: draft.cadence === "weekly" ? sortedDays(draft.daysOfWeek) : [],
		hour: interval ? 0 : (parsePart(draft.hour, 23) ?? 0),
		minute: interval ? 0 : (parsePart(draft.minute, 59) ?? 0),
		interval_minutes: interval ? (parsePart(draft.intervalMinutes, 10080) ?? 0) : 0,
		enabled: draft.enabled,
		notify_mode: draft.notifyMode,
		notify_keyword: draft.notifyMode === "keyword" ? draft.notifyKeyword.trim() : "",
	};
}
