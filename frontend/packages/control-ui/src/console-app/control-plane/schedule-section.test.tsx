// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ScheduleSection } from "./schedule-section";

const { mockClient } = vi.hoisted(() => ({
	mockClient: {
		listSchedules: vi.fn(),
		createSchedule: vi.fn(),
		updateSchedule: vi.fn(),
		deleteSchedule: vi.fn(),
		runSchedule: vi.fn(),
	},
}));

vi.mock("../../context", () => ({ useControlApi: () => ({ client: mockClient }) }));

const schedule = {
	id: "sch_1",
	project_key: "p1",
	name: "日记检查",
	instruction: "检查今天日记",
	timezone: "Asia/Shanghai",
	cadence: "daily" as const,
	days_of_week: [],
	hour: 21,
	minute: 0,
	enabled: true,
	notify_mode: "always" as const,
	notify_keyword: "",
	next_run_at: null,
	last_run: {
		status: "sent" as const,
		at: "2026-11-29T13:00:00Z",
		node_id: "n1",
		session_id: "s1",
		error: "",
	},
};

beforeEach(() => {
	mockClient.listSchedules.mockResolvedValue([schedule]);
	mockClient.createSchedule.mockResolvedValue(schedule);
	mockClient.updateSchedule.mockResolvedValue(schedule);
	mockClient.deleteSchedule.mockResolvedValue(null);
	mockClient.runSchedule.mockResolvedValue({
		status: "sent",
		at: "",
		node_id: "n1",
		session_id: "s1",
	});
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe("ScheduleSection", () => {
	it("列出计划并展示频率与最近触发", async () => {
		render(<ScheduleSection projectKey="p1" online onOpenSession={vi.fn()} />);
		expect(await screen.findByText("日记检查")).toBeTruthy();
		expect(screen.getByText("每天 21:00")).toBeTruthy();
		expect(screen.getByText(/已触发/)).toBeTruthy();
	});

	it("新建计划提交输入", async () => {
		render(<ScheduleSection projectKey="p1" online onOpenSession={vi.fn()} />);
		fireEvent.click(await screen.findByRole("button", { name: "新建" }));
		fireEvent.change(screen.getByLabelText("名称"), { target: { value: "日记检查" } });
		fireEvent.change(screen.getByLabelText("Prompt"), { target: { value: "检查今天日记" } });
		fireEvent.click(screen.getByRole("button", { name: "保存" }));
		await waitFor(() => expect(mockClient.createSchedule).toHaveBeenCalled());
	});

	it("立即运行成功后打开会话", async () => {
		const onOpenSession = vi.fn();
		render(<ScheduleSection projectKey="p1" online onOpenSession={onOpenSession} />);
		fireEvent.click(await screen.findByRole("button", { name: "立即运行" }));
		await waitFor(() => expect(onOpenSession).toHaveBeenCalledWith("n1", "s1"));
	});

	it("节点离线时禁用立即运行", async () => {
		render(<ScheduleSection projectKey="p1" online={false} onOpenSession={vi.fn()} />);
		const button = await screen.findByRole("button", { name: "立即运行" });
		expect(button).toBeDisabled();
	});

	it("切换启用状态提交补丁", async () => {
		render(<ScheduleSection projectKey="p1" online onOpenSession={vi.fn()} />);
		fireEvent.click(await screen.findByLabelText("启用 日记检查"));
		await waitFor(() =>
			expect(mockClient.updateSchedule).toHaveBeenCalledWith("sch_1", { enabled: false }),
		);
	});

	it("编辑时回填计划并只提交补丁", async () => {
		render(<ScheduleSection projectKey="p1" online onOpenSession={vi.fn()} />);
		fireEvent.click(await screen.findByRole("button", { name: "编辑" }));
		expect(screen.getByLabelText("名称")).toHaveValue("日记检查");
		expect(screen.getByLabelText("Prompt")).toHaveValue("检查今天日记");
		fireEvent.click(screen.getByRole("button", { name: "保存" }));
		await waitFor(() =>
			expect(mockClient.updateSchedule).toHaveBeenCalledWith(
				"sch_1",
				expect.objectContaining({ name: "日记检查", cadence: "daily", hour: 21, minute: 0 }),
			),
		);
		expect(mockClient.updateSchedule.mock.calls[0]?.[1]).not.toHaveProperty("project_key");
	});
});
