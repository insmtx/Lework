import type { Schedule } from "@lework/api";
import { describe, expect, it } from "vitest";
import {
	emptyScheduleForm,
	projectSchedules,
	scheduleFormFrom,
	toScheduleDraft,
	toScheduleInput,
	toScheduleUpdate,
	validateScheduleForm,
} from "./model";

function schedule(overrides: Partial<Schedule> = {}): Schedule {
	return {
		id: "s1",
		project_key: "p1",
		name: "日记检查",
		instruction: "检查今天日记",
		timezone: "Asia/Shanghai",
		cadence: "daily",
		days_of_week: [],
		hour: 9,
		minute: 5,
		interval_minutes: 0,
		enabled: true,
		notify_mode: "always",
		notify_keyword: "",
		next_run_at: null,
		last_run: null,
		...overrides,
	};
}

function filled() {
	return {
		...emptyScheduleForm("Asia/Shanghai"),
		name: "日记检查",
		instruction: "检查今天日记",
	};
}

describe("emptyScheduleForm / scheduleFormFrom", () => {
	it("空表单给出可直接保存的两位输入", () => {
		const form = emptyScheduleForm("Europe/Berlin");
		expect(form.timezone).toBe("Europe/Berlin");
		expect(form.hour).toBe("09");
		expect(form.minute).toBe("00");
		expect(form.intervalMinutes).toBe("60");
		expect(validateScheduleForm({ ...form, name: "x", instruction: "y" })).toBeNull();
	});

	it("回填把数字补成两位，间隔缺省补 60", () => {
		const form = scheduleFormFrom(schedule({ cadence: "weekly", days_of_week: [1, 3] }));
		expect(form.hour).toBe("09");
		expect(form.minute).toBe("05");
		expect(form.intervalMinutes).toBe("60");
		expect(form.daysOfWeek).toEqual([1, 3]);
	});
});

describe("validateScheduleForm", () => {
	it("空串不会静默变成 0", () => {
		expect(validateScheduleForm({ ...filled(), hour: "" })).not.toBeNull();
		expect(validateScheduleForm({ ...filled(), minute: " " })).not.toBeNull();
	});

	it("字母与负数不通过", () => {
		expect(validateScheduleForm({ ...filled(), hour: "ab" })).not.toBeNull();
		expect(validateScheduleForm({ ...filled(), minute: "-1" })).not.toBeNull();
	});

	it("间隔模式校验分钟数", () => {
		const form = { ...filled(), cadence: "interval" as const, intervalMinutes: "" };
		expect(validateScheduleForm(form)).not.toBeNull();
		expect(validateScheduleForm({ ...form, intervalMinutes: "120" })).toBeNull();
		expect(validateScheduleForm({ ...form, intervalMinutes: "4" })).not.toBeNull();
	});
});

describe("toScheduleInput / toScheduleUpdate", () => {
	it("解析两位输入并带上项目键", () => {
		const input = toScheduleInput({ ...filled(), hour: "09", minute: "05" }, "p1");
		expect(input.project_key).toBe("p1");
		expect(input.hour).toBe(9);
		expect(input.minute).toBe(5);
		expect(input.name).toBe("日记检查");
	});

	it("间隔模式清空时分与星期", () => {
		const input = toScheduleUpdate({
			...filled(),
			cadence: "interval",
			intervalMinutes: "120",
			daysOfWeek: [1, 3],
			hour: "21",
			minute: "30",
		});
		expect(input.interval_minutes).toBe(120);
		expect(input.days_of_week).toEqual([]);
		expect(input.hour).toBe(0);
		expect(input.minute).toBe(0);
		expect(input).not.toHaveProperty("project_key");
	});

	it("toScheduleDraft 把非法输入转成 NaN 交给共享校验", () => {
		expect(Number.isNaN(toScheduleDraft({ ...filled(), hour: "" }).hour)).toBe(true);
	});
});

describe("projectSchedules", () => {
	it("只保留目标项目", () => {
		const all = [schedule(), schedule({ id: "s2", project_key: "p2" })];
		expect(projectSchedules(all, "p1")).toHaveLength(1);
		expect(projectSchedules(all, "p1")[0]?.id).toBe("s1");
	});
});
