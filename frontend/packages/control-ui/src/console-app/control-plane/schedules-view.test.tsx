// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import type { ApiClient, Schedule } from "@lework/api";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ControlApiProvider } from "../../context";
import { SchedulesView } from "./schedules-view";

const schedule: Schedule = {
	id: "sch1",
	project_key: "p1",
	name: "每日巡检",
	instruction: "检查构建",
	timezone: "Asia/Shanghai",
	cadence: "daily",
	days_of_week: [],
	hour: 21,
	minute: 0,
	interval_minutes: 0,
	enabled: true,
	notify_mode: "always",
	notify_keyword: "",
	next_run_at: "2026-12-03T13:00:00Z",
	last_run: null,
};

function fakeClient(overrides: Partial<ApiClient> = {}) {
	return {
		listSchedules: vi.fn().mockResolvedValue([schedule]),
		listProjects: vi.fn().mockResolvedValue([
			{ key: "p1", id: "p1", canonical: "/work/demo", alias: "项目甲", nodes: [], last_seen: "" },
		]),
		listNodes: vi.fn().mockResolvedValue([{ id: "n1", name: "本机", connected: true }]),
		updateSchedule: vi.fn().mockResolvedValue({ ...schedule, enabled: false }),
		...overrides,
	} as unknown as ApiClient;
}

function renderView(client: ApiClient) {
	return render(
		<ControlApiProvider client={client}>
			<SchedulesView />
		</ControlApiProvider>,
	);
}

afterEach(cleanup);

describe("SchedulesView", () => {
	it("lists schedules with project, cadence and next run", async () => {
		renderView(fakeClient());

		expect(await screen.findByText("每日巡检")).toBeInTheDocument();
		expect(screen.getByText("项目甲")).toBeInTheDocument();
		expect(screen.getByText("每天 21:00")).toBeInTheDocument();
		expect(screen.getByText(/下次/)).toBeInTheDocument();
	});

	it("toggles a schedule on the shared list", async () => {
		const client = fakeClient();
		renderView(client);

		const toggle = await screen.findByLabelText("启用 每日巡检");
		fireEvent.click(toggle);

		await waitFor(() => expect(client.updateSchedule).toHaveBeenCalledWith("sch1", { enabled: false }));
	});

	it("shows an empty state when there are no schedules", async () => {
		renderView(fakeClient({ listSchedules: vi.fn().mockResolvedValue([]) }));

		expect(await screen.findByText("还没有定时任务")).toBeInTheDocument();
	});

	it("surfaces load failures", async () => {
		renderView(
			fakeClient({ listSchedules: vi.fn().mockRejectedValue(new Error("网关不可用")) }),
		);

		expect(await screen.findByRole("alert")).toHaveTextContent("网关不可用");
	});
});
