// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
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
	interval_minutes: 0,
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

const otherSchedule = {
	...schedule,
	id: "sch_2",
	project_key: "p2",
	name: "别的计划",
	last_run: null,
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
		await waitFor(() =>
			expect(mockClient.createSchedule).toHaveBeenCalledWith(
				expect.objectContaining({
					project_key: "p1",
					name: "日记检查",
					instruction: "检查今天日记",
				}),
			),
		);
	});

	it("新建间隔计划提交间隔并清空时分", async () => {
		render(<ScheduleSection projectKey="p1" online onOpenSession={vi.fn()} />);
		fireEvent.click(await screen.findByRole("button", { name: "新建" }));
		fireEvent.change(screen.getByLabelText("名称"), { target: { value: "巡检" } });
		fireEvent.change(screen.getByLabelText("Prompt"), { target: { value: "查看构建" } });
		fireEvent.change(screen.getByLabelText("频率"), { target: { value: "interval" } });
		fireEvent.change(screen.getByLabelText("间隔（分钟）"), { target: { value: "120" } });
		fireEvent.click(screen.getByRole("button", { name: "保存" }));
		await waitFor(() =>
			expect(mockClient.createSchedule).toHaveBeenCalledWith(
				expect.objectContaining({
					cadence: "interval",
					interval_minutes: 120,
					days_of_week: [],
					hour: 0,
					minute: 0,
				}),
			),
		);
	});

	it("只显示当前项目的计划", async () => {
		mockClient.listSchedules.mockResolvedValue([schedule, otherSchedule]);
		render(<ScheduleSection projectKey="p1" online onOpenSession={vi.fn()} />);
		expect(await screen.findByText("日记检查")).toBeTruthy();
		expect(screen.queryByText("别的计划")).toBeNull();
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

	it("立即运行缺少节点或会话时不打开会话", async () => {
		mockClient.runSchedule.mockResolvedValue({ status: "sent", at: "" });
		const onOpenSession = vi.fn();
		render(<ScheduleSection projectKey="p1" online onOpenSession={onOpenSession} />);
		fireEvent.click(await screen.findByRole("button", { name: "立即运行" }));
		expect(await screen.findByText("已触发，但没有返回会话")).toBeTruthy();
		expect(onOpenSession).not.toHaveBeenCalled();
	});

	it("运行排队中不算失败", async () => {
		mockClient.runSchedule.mockResolvedValue({ status: "pending", at: "" });
		const onOpenSession = vi.fn();
		render(<ScheduleSection projectKey="p1" online onOpenSession={onOpenSession} />);
		fireEvent.click(await screen.findByRole("button", { name: "立即运行" }));
		expect(await screen.findByText("已排队")).toBeTruthy();
		expect(onOpenSession).not.toHaveBeenCalled();
	});

	it("删除失败时保留确认框并展示错误", async () => {
		mockClient.deleteSchedule.mockRejectedValue(new Error("删不掉"));
		render(<ScheduleSection projectKey="p1" online onOpenSession={vi.fn()} />);
		fireEvent.click(await screen.findByRole("button", { name: "删除" }));
		const dialog = await screen.findByRole("dialog");
		fireEvent.click(within(dialog).getByRole("button", { name: "删除" }));
		await waitFor(() => expect(mockClient.deleteSchedule).toHaveBeenCalledWith("sch_1"));
		expect(await screen.findByText("删不掉")).toBeTruthy();
		expect(screen.getByText("删除计划")).toBeTruthy();
	});
});
