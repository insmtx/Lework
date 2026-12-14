import type { Schedule } from "@lework/api";
import { describe, expect, it } from "vitest";
import type { ScheduleDraft } from "./model";
import {
	cadenceLabel,
	emptyScheduleDraft,
	lastRunLabel,
	runErrorLabel,
	runOutcome,
	runStatusLabel,
	scheduleDraftFrom,
	toScheduleInput,
	triggerLabel,
	validateScheduleDraft,
} from "./model";

const draft: ScheduleDraft = {
	name: "日记检查",
	instruction: "检查今天日记",
	cadence: "daily",
	daysOfWeek: [],
	hour: 21,
	minute: 0,
	intervalMinutes: 60,
	timezone: "Asia/Shanghai",
	notifyMode: "always",
	notifyKeyword: "",
	enabled: true,
};

function schedule(overrides: Partial<Schedule> = {}): Schedule {
	return {
		id: "s1",
		project_key: "p1",
		name: "日记检查",
		instruction: "检查今天日记",
		timezone: "Asia/Shanghai",
		cadence: "daily",
		days_of_week: [],
		hour: 0,
		minute: 0,
		interval_minutes: 0,
		enabled: true,
		notify_mode: "always",
		notify_keyword: "",
		next_run_at: null,
		last_run: null,
		...overrides,
	};
}

describe("cadenceLabel", () => {
	it("daily 显示每天时间", () => {
		expect(cadenceLabel(schedule({ hour: 21, minute: 0 }))).toBe("每天 21:00");
	});
	it("weekly 显示星期", () => {
		expect(
			cadenceLabel(schedule({ cadence: "weekly", hour: 9, minute: 5, days_of_week: [1, 3] })),
		).toBe("每周一、三 09:05");
	});
	it("labels interval cadence", () => {
		expect(cadenceLabel(schedule({ cadence: "interval", interval_minutes: 120 }))).toBe(
			"每 2 小时",
		);
		expect(cadenceLabel(schedule({ cadence: "interval", interval_minutes: 30 }))).toBe(
			"每 30 分钟",
		);
	});
	it("weekly 排序且不修改入参，空天不输出裸每周", () => {
		const days = [3, 1, 3];
		expect(
			cadenceLabel(schedule({ cadence: "weekly", hour: 9, minute: 5, days_of_week: days })),
		).toBe("每周一、三 09:05");
		expect(days).toEqual([3, 1, 3]);
		expect(cadenceLabel(schedule({ cadence: "weekly", days_of_week: [] }))).toContain("未选择");
	});
});

describe("lastRunLabel", () => {
	it("skipped 展开原因", () => {
		expect(lastRunLabel({ status: "skipped", at: "", error: "no online node" })).toContain(
			"已跳过",
		);
	});
	it("skipped 把后端错误码翻成中文", () => {
		expect(lastRunLabel({ status: "skipped", at: "", error: "no_target" })).toContain("无在线节点");
		expect(lastRunLabel({ status: "skipped", at: "", error: "no_target" })).not.toContain(
			"no_target",
		);
		expect(lastRunLabel({ status: "skipped", at: "", error: "overdue" })).toContain("已过期");
		expect(lastRunLabel({ status: "skipped", at: "", error: "overdue" })).not.toContain("overdue");
	});
	it("skipped 未知码原样保留", () => {
		expect(lastRunLabel({ status: "skipped", at: "", error: "boom" })).toContain("boom");
	});
	it("无记录显示尚未运行", () => {
		expect(lastRunLabel()).toBe("尚未运行");
	});
});

describe("runErrorLabel", () => {
	it("已知错误码翻成中文，未知码原样返回", () => {
		expect(runErrorLabel("no_target: 没有在线节点")).toBe("无在线节点");
		expect(runErrorLabel(" overdue ")).toBe("已过期");
		expect(runErrorLabel("boom")).toBe("boom");
	});
});

describe("runStatusLabel / triggerLabel", () => {
	it("状态文案不带错误细节", () => {
		expect(runStatusLabel("sent")).toBe("已触发");
		expect(runStatusLabel("failed")).toBe("失败");
		expect(runStatusLabel("skipped")).toBe("已跳过");
		expect(runStatusLabel("pending")).toBe("排队中");
	});
	it("触发方式区分定时与手动", () => {
		expect(triggerLabel("scheduled")).toBe("定时");
		expect(triggerLabel("manual")).toBe("手动");
		expect(triggerLabel(undefined)).toBe("");
	});
});

describe("runOutcome", () => {
	it("已触发且有会话时打开会话", () => {
		expect(runOutcome({ status: "sent", at: "", node_id: "n1", session_id: "s1" })).toEqual({
			open: { nodeID: "n1", sessionID: "s1" },
		});
	});
	it("已触发但缺会话时只给提示", () => {
		expect(runOutcome({ status: "sent", at: "" }).message).toContain("没有返回会话");
	});
	it("跳过时翻译原因", () => {
		expect(runOutcome({ status: "skipped", at: "", error: "no_target" }).message).toContain(
			"无在线节点",
		);
	});
});

describe("validateScheduleDraft", () => {
	it("合法草稿返回 null", () => {
		expect(validateScheduleDraft(draft)).toBeNull();
	});
	it("关键词模式必须填关键词", () => {
		expect(
			validateScheduleDraft({ ...draft, notifyMode: "keyword", notifyKeyword: " " }),
		).not.toBeNull();
	});
	it("名称按码点限制 100 字符", () => {
		expect(validateScheduleDraft({ ...draft, name: "字".repeat(100) })).toBeNull();
		expect(validateScheduleDraft({ ...draft, name: "字".repeat(101) })).not.toBeNull();
	});
	it("小时与分钟边界", () => {
		expect(validateScheduleDraft({ ...draft, hour: 0, minute: 0 })).toBeNull();
		expect(validateScheduleDraft({ ...draft, hour: 23, minute: 59 })).toBeNull();
		expect(validateScheduleDraft({ ...draft, hour: 24 })).not.toBeNull();
		expect(validateScheduleDraft({ ...draft, minute: 60 })).not.toBeNull();
	});
	it("NaN 输入不通过", () => {
		expect(validateScheduleDraft({ ...draft, hour: Number.NaN })).not.toBeNull();
		expect(
			validateScheduleDraft({ ...draft, cadence: "interval", intervalMinutes: Number.NaN }),
		).not.toBeNull();
	});
	it("weekly 至少一天", () => {
		expect(validateScheduleDraft({ ...draft, cadence: "weekly", daysOfWeek: [] })).not.toBeNull();
	});
});

describe("toScheduleInput", () => {
	it("toScheduleInput 去空白", () => {
		expect(toScheduleInput({ ...draft, name: "  日记  " }, "p1").name).toBe("日记");
	});
	it("weekly 去重排序且不修改草稿", () => {
		const source: ScheduleDraft = { ...draft, cadence: "weekly", daysOfWeek: [3, 1, 3] };
		const input = toScheduleInput(source, "p1");
		expect(input.days_of_week).toEqual([1, 3]);
		expect(input.project_key).toBe("p1");
		expect(source.daysOfWeek).toEqual([3, 1, 3]);
	});
	it("daily 传空天数组，非关键词模式关键词为空", () => {
		const input = toScheduleInput(
			{ ...draft, notifyMode: "always", notifyKeyword: "  提醒  " },
			"p1",
		);
		expect(input.days_of_week).toEqual([]);
		expect(input.notify_keyword).toBe("");
		expect(input.interval_minutes).toBe(0);
	});
	it("interval 只提交间隔，清空星期与时分", () => {
		const input = toScheduleInput(
			{
				...draft,
				cadence: "interval",
				intervalMinutes: 120,
				daysOfWeek: [1, 3],
				hour: 21,
				minute: 30,
			},
			"p1",
		);
		expect(input.interval_minutes).toBe(120);
		expect(input.days_of_week).toEqual([]);
		expect(input.hour).toBe(0);
		expect(input.minute).toBe(0);
	});
	it("interval 间隔越界报错", () => {
		expect(
			validateScheduleDraft({ ...draft, cadence: "interval", intervalMinutes: 4 }),
		).not.toBeNull();
		expect(
			validateScheduleDraft({ ...draft, cadence: "interval", intervalMinutes: 10081 }),
		).not.toBeNull();
		expect(
			validateScheduleDraft({ ...draft, cadence: "interval", intervalMinutes: 60 }),
		).toBeNull();
	});
});

describe("draft helpers", () => {
	it("空草稿使用给定时区且字段可保存", () => {
		const empty = emptyScheduleDraft("Europe/Berlin");
		expect(empty.timezone).toBe("Europe/Berlin");
		expect(empty.cadence).toBe("daily");
		expect(validateScheduleDraft({ ...empty, name: "x", instruction: "y" })).toBeNull();
	});
	it("回填保留原计划字段", () => {
		const filled = scheduleDraftFrom(
			schedule({ cadence: "weekly", days_of_week: [1, 3], hour: 9, minute: 5 }),
		);
		expect(filled.daysOfWeek).toEqual([1, 3]);
		expect(filled.hour).toBe(9);
		expect(filled.minute).toBe(5);
	});
});
