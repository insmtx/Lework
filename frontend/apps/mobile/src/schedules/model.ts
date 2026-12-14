import type { Schedule, ScheduleCadence, ScheduleInput, ScheduleNotifyMode } from "@lework/api";
import { type ScheduleDraft, toSchedulePatch, validateScheduleDraft } from "@lework/schedule-model";

/** ScheduleForm 是移动端表单状态：时分与间隔保留原始字符串，空串不会被当成 0。 */
export type ScheduleForm = {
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

/** emptyScheduleForm 给新建表单一组能直接保存的默认值。 */
export function emptyScheduleForm(timezone = deviceTimeZone()): ScheduleForm {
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

/** scheduleFormFrom 把已有计划回填到移动端表单（时分是字符串）。 */
export function scheduleFormFrom(schedule: Schedule): ScheduleForm {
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

/** parsePart 只接受纯数字；空串、字母与负数都转成 NaN，交给共享校验报错。 */
function parsePart(raw: string): number {
	const trimmed = raw.trim();
	return /^\d+$/.test(trimmed) ? Number(trimmed) : Number.NaN;
}

/** toScheduleDraft 把字符串表单转成共享草稿，非法输入保持 NaN。 */
export function toScheduleDraft(form: ScheduleForm): ScheduleDraft {
	return {
		name: form.name,
		instruction: form.instruction,
		cadence: form.cadence,
		daysOfWeek: form.daysOfWeek,
		hour: parsePart(form.hour),
		minute: parsePart(form.minute),
		intervalMinutes: parsePart(form.intervalMinutes),
		timezone: form.timezone,
		notifyMode: form.notifyMode,
		notifyKeyword: form.notifyKeyword,
		enabled: form.enabled,
	};
}

/** validateScheduleForm 复用共享规则，移动端不再维护第二份校验。 */
export function validateScheduleForm(form: ScheduleForm): string | null {
	return validateScheduleDraft(toScheduleDraft(form));
}

/** toScheduleInput 产出可直接提交给控制面的负载。 */
export function toScheduleInput(form: ScheduleForm, projectKey: string): ScheduleInput {
	return { project_key: projectKey, ...toScheduleUpdate(form) };
}

/** toScheduleUpdate 与新建共用字段，但 PATCH 不需要重复项目键。 */
export function toScheduleUpdate(form: ScheduleForm): Omit<ScheduleInput, "project_key"> {
	return toSchedulePatch(toScheduleDraft(form));
}

/** projectSchedules 只保留当前项目的计划；接口返回的是用户全部计划。 */
export function projectSchedules(all: readonly Schedule[], projectKey: string): Schedule[] {
	return all.filter((item) => item.project_key === projectKey);
}
