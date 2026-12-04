import type { Schedule, ScheduleRun } from "@lework/api";
import { describe, expect, it } from "vitest";

import {
	emptyScheduleDraft,
	projectSchedules,
	scheduleCadenceLabel,
	scheduleDraftFrom,
	scheduleRunErrorLabel,
	scheduleRunLabel,
	scheduleRunOutcome,
	toScheduleInput,
	toScheduleUpdate,
	validateScheduleDraft,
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
		hour: 21,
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

describe("projectSchedules", () => {
	it("只保留当前项目的计划，不改入参", () => {
		const all = [schedule({ id: "a" }), schedule({ id: "b", project_key: "p2" })];
		expect(projectSchedules(all, "p1").map((item) => item.id)).toEqual(["a"]);
		expect(all).toHaveLength(2);
	});
});

describe("scheduleCadenceLabel", () => {
	it("daily 显示每天时间", () => {
		expect(scheduleCadenceLabel(schedule({ hour: 9, minute: 5 }))).toBe("每天 09:05");
	});
	it("weekly 排序去重", () => {
		expect(
			scheduleCadenceLabel(
				schedule({ cadence: "weekly", days_of_week: [3, 1, 3], hour: 9, minute: 5 }),
			),
		).toBe("每周一、三 09:05");
	});
	it("interval 整除小时，否则分钟", () => {
		expect(scheduleCadenceLabel(schedule({ cadence: "interval", interval_minutes: 120 }))).toBe(
			"每 2 小时",
		);
		expect(scheduleCadenceLabel(schedule({ cadence: "interval", interval_minutes: 30 }))).toBe(
			"每 30 分钟",
		);
	});
});

describe("scheduleRunLabel", () => {
	it("无记录显示尚未运行", () => {
		expect(scheduleRunLabel()).toBe("尚未运行");
	});
	it("skipped 把后端错误码翻成中文", () => {
		const label = scheduleRunLabel({ status: "skipped", at: "", error: "no_target" });
		expect(label).toContain("无在线节点");
		expect(label).not.toContain("no_target");
	});
	it("failed 保留错误文案", () => {
		expect(scheduleRunLabel({ status: "failed", at: "", error: "boom" })).toContain("boom");
	});
});

describe("scheduleRunErrorLabel", () => {
	it("已知错误码翻成中文，未知码原样返回", () => {
		expect(scheduleRunErrorLabel("no_target: 没有在线节点")).toBe("无在线节点");
		expect(scheduleRunErrorLabel(" overdue ")).toBe("已过期");
		expect(scheduleRunErrorLabel("boom")).toBe("boom");
	});
});

describe("scheduleRunOutcome", () => {
	it("sent 且带会话时返回要打开的会话", () => {
		expect(
			scheduleRunOutcome({
				status: "sent",
				at: "",
				node_id: "n1",
				session_id: "ses1",
			} satisfies ScheduleRun),
		).toEqual({ open: { nodeID: "n1", sessionID: "ses1" } });
	});
	it("sent 但缺少会话时给出提示", () => {
		expect(scheduleRunOutcome({ status: "sent", at: "" })).toEqual({
			message: "已触发，但没有返回会话",
		});
	});
	it("pending / skipped / failed 都只给提示", () => {
		expect(scheduleRunOutcome({ status: "pending", at: "" }).message).toBe("已排队");
		expect(scheduleRunOutcome({ status: "skipped", at: "", error: "overdue" }).message).toBe(
			"已跳过：已过期",
		);
		expect(scheduleRunOutcome({ status: "failed", at: "", error: "boom" }).message).toBe("boom");
	});
});

const draft = emptyScheduleDraft("Asia/Shanghai");

describe("emptyScheduleDraft / scheduleDraftFrom", () => {
	it("默认每天九点、启用、只推送", () => {
		expect(draft.cadence).toBe("daily");
		expect(draft.hour).toBe("09");
		expect(draft.minute).toBe("00");
		expect(draft.enabled).toBe(true);
		expect(draft.notifyMode).toBe("always");
	});
	it("从计划回填成字符串时分", () => {
		const filled = scheduleDraftFrom(
			schedule({ hour: 7, minute: 5, cadence: "weekly", days_of_week: [1] }),
		);
		expect(filled.hour).toBe("07");
		expect(filled.minute).toBe("05");
		expect(filled.daysOfWeek).toEqual([1]);
	});
});

describe("validateScheduleDraft", () => {
	it("合法草稿返回 null", () => {
		expect(validateScheduleDraft({ ...draft, name: "日记", instruction: "检查" })).toBeNull();
	});
	it("名称与指令必填", () => {
		expect(validateScheduleDraft({ ...draft, name: "  ", instruction: "检查" })).not.toBeNull();
		expect(validateScheduleDraft({ ...draft, name: "日记", instruction: "  " })).not.toBeNull();
	});
	it("每周至少一天", () => {
		expect(
			validateScheduleDraft({
				...draft,
				name: "日记",
				instruction: "检查",
				cadence: "weekly",
				daysOfWeek: [],
			}),
		).not.toBeNull();
	});
	it("时分边界", () => {
		expect(
			validateScheduleDraft({
				...draft,
				name: "日记",
				instruction: "检查",
				hour: "00",
				minute: "00",
			}),
		).toBeNull();
		expect(
			validateScheduleDraft({
				...draft,
				name: "日记",
				instruction: "检查",
				hour: "23",
				minute: "59",
			}),
		).toBeNull();
		expect(
			validateScheduleDraft({ ...draft, name: "日记", instruction: "检查", hour: "24" }),
		).not.toBeNull();
		expect(
			validateScheduleDraft({ ...draft, name: "日记", instruction: "检查", minute: "60" }),
		).not.toBeNull();
		expect(
			validateScheduleDraft({ ...draft, name: "日记", instruction: "检查", hour: "" }),
		).not.toBeNull();
	});
	it("关键词模式必须填关键词", () => {
		expect(
			validateScheduleDraft({
				...draft,
				name: "日记",
				instruction: "检查",
				notifyMode: "keyword",
				notifyKeyword: " ",
			}),
		).not.toBeNull();
	});
});

describe("toScheduleInput", () => {
	it("去空白并按数字提交，weekly 去重排序且不改草稿", () => {
		const source = {
			...draft,
			name: "  日记  ",
			instruction: " 检查 ",
			cadence: "weekly" as const,
			daysOfWeek: [3, 1, 3],
		};
		const input = toScheduleInput(source, "p1");
		expect(input.name).toBe("日记");
		expect(input.instruction).toBe("检查");
		expect(input.project_key).toBe("p1");
		expect(input.hour).toBe(9);
		expect(input.minute).toBe(0);
		expect(input.days_of_week).toEqual([1, 3]);
		expect(source.daysOfWeek).toEqual([3, 1, 3]);
	});
	it("daily 不提交星期，关键词只在关键词模式提交", () => {
		const input = toScheduleInput(
			{ ...draft, name: "日记", instruction: "检查", notifyMode: "always", notifyKeyword: "保留" },
			"p1",
		);
		expect(input.days_of_week).toEqual([]);
		expect(input.notify_keyword).toBe("");
	});
	it("toScheduleUpdate 不带项目键", () => {
		expect(toScheduleUpdate({ ...draft, name: "日记", instruction: "检查" })).not.toHaveProperty(
			"project_key",
		);
	});
	it("interval 只提交间隔，清空星期与时分；其他频率清空间隔", () => {
		const interval = toScheduleInput(
			{
				...draft,
				name: "日记",
				instruction: "检查",
				cadence: "interval",
				intervalMinutes: "120",
				daysOfWeek: [1],
			},
			"p1",
		);
		expect(interval.interval_minutes).toBe(120);
		expect(interval.days_of_week).toEqual([]);
		expect(interval.hour).toBe(0);
		expect(interval.minute).toBe(0);
		expect(toScheduleUpdate({ ...draft, name: "日记", instruction: "检查" }).interval_minutes).toBe(
			0,
		);
	});
});
