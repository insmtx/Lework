// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ProjectView } from "./project-view";

const { mockClient } = vi.hoisted(() => ({
	mockClient: {
		listProjects: vi.fn(),
		listNodes: vi.fn(),
		listSessions: vi.fn(),
		getOverview: vi.fn(),
		createSession: vi.fn(),
		sendPrompt: vi.fn(),
		uploadFile: vi.fn(),
		setProjectPrimaryNode: vi.fn(),
		setProjectArchived: vi.fn(),
		renameSession: vi.fn(),
		deleteSession: vi.fn(),
		listSchedules: vi.fn(),
		createSchedule: vi.fn(),
		updateSchedule: vi.fn(),
		deleteSchedule: vi.fn(),
		runSchedule: vi.fn(),
		getPreferences: vi.fn(),
		setPreference: vi.fn(),
	},
}));

vi.mock("../../context", () => ({ useControlApi: () => ({ client: mockClient }) }));

const project = {
	key: "p1",
	id: "p1",
	canonical: "/work/demo",
	alias: "演示",
	primary_node_id: "n1",
	nodes: [{ node_id: "n1", online: true, last_seen: "", canonical: "/box/demo" }],
	last_seen: "",
};

beforeEach(() => {
	mockClient.listProjects.mockResolvedValue([project]);
	mockClient.listNodes.mockResolvedValue([
		{ id: "n1", name: "本机", connected: true, capabilities: [], workspace_roots: ["/box"] },
	]);
	mockClient.listSessions.mockResolvedValue([
		{
			id: "s1",
			title: "修复登录",
			projectID: "p1",
			directory: "/box/demo",
			updatedAt: "2026-11-30T10:00:00Z",
		},
	]);
	mockClient.getOverview.mockResolvedValue([]);
	mockClient.createSession.mockResolvedValue({ id: "s2", directory: "/box/demo" });
	mockClient.sendPrompt.mockResolvedValue("ok");
	mockClient.listSchedules.mockResolvedValue([]);
	mockClient.deleteSession.mockResolvedValue(undefined);
	mockClient.getPreferences.mockResolvedValue({});
	mockClient.setPreference.mockResolvedValue(undefined);
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe("ProjectView", () => {
	it("显示项目与会话，不出现节点列表", async () => {
		render(
			<ProjectView
				projectKey="p1"
				onBack={vi.fn()}
				onOpenSession={vi.fn()}
				onOpenFiles={vi.fn()}
			/>,
		);
		expect(await screen.findByRole("heading", { name: "演示" })).toBeTruthy();
		expect(await screen.findByText("修复登录")).toBeTruthy();
		expect(screen.getByLabelText("返回项目列表")).toBeTruthy();
		expect(screen.queryByLabelText("选择电脑")).toBeNull();
	});

	it("点击会话带上所在节点", async () => {
		const onOpenSession = vi.fn();
		render(
			<ProjectView
				projectKey="p1"
				onBack={vi.fn()}
				onOpenSession={onOpenSession}
				onOpenFiles={vi.fn()}
			/>,
		);
		fireEvent.click(await screen.findByText("修复登录"));
		expect(onOpenSession).toHaveBeenCalledWith("n1", "s1");
	});

	it("发送使用项目在当前节点上的 canonical", async () => {
		const onOpenSession = vi.fn();
		render(
			<ProjectView
				projectKey="p1"
				onBack={vi.fn()}
				onOpenSession={onOpenSession}
				onOpenFiles={vi.fn()}
			/>,
		);
		await screen.findByRole("heading", { name: "演示" });
		fireEvent.change(screen.getByLabelText("任务内容"), { target: { value: "继续" } });
		fireEvent.click(screen.getByLabelText("发送任务"));
		await waitFor(() => expect(onOpenSession).toHaveBeenCalledWith("n1", "s2"));
		expect(mockClient.createSession).toHaveBeenCalledWith("n1", "/box/demo", undefined);
	});

	it("切换主节点调用 setProjectPrimaryNode", async () => {
		mockClient.listProjects.mockResolvedValue([
			{
				...project,
				nodes: [
					{ node_id: "n1", online: true, last_seen: "", canonical: "/box/demo" },
					{ node_id: "n2", online: true, last_seen: "", canonical: "/box/demo" },
				],
			},
		]);
		mockClient.listNodes.mockResolvedValue([
			{ id: "n1", name: "本机", connected: true, capabilities: [], workspace_roots: ["/box"] },
			{ id: "n2", name: "远端", connected: true, capabilities: [], workspace_roots: ["/box"] },
		]);
		render(
			<ProjectView
				projectKey="p1"
				onBack={vi.fn()}
				onOpenSession={vi.fn()}
				onOpenFiles={vi.fn()}
			/>,
		);
		await screen.findByRole("heading", { name: "演示" });
		fireEvent.change(screen.getByLabelText("主节点"), { target: { value: "n2" } });
		await waitFor(() => expect(mockClient.setProjectPrimaryNode).toHaveBeenCalledWith("p1", "n2"));
	});

	it("项目页可以归档并取消归档", async () => {
		mockClient.setProjectArchived.mockResolvedValue(null);
		render(
			<ProjectView
				projectKey="p1"
				onBack={vi.fn()}
				onOpenSession={vi.fn()}
				onOpenFiles={vi.fn()}
			/>,
		);
		await screen.findByRole("heading", { name: "演示" });
		fireEvent.click(screen.getByText("归档"));
		await waitFor(() => expect(mockClient.setProjectArchived).toHaveBeenCalledWith("p1", true));
		expect(await screen.findByText("已归档")).toBeTruthy();
		fireEvent.click(screen.getByText("取消归档"));
		await waitFor(() => expect(mockClient.setProjectArchived).toHaveBeenCalledWith("p1", false));
	});

	it("按节点筛选会话，不影响发送目标", async () => {
		mockClient.listProjects.mockResolvedValue([
			{
				...project,
				nodes: [
					{ node_id: "n1", online: true, last_seen: "", canonical: "/box/demo" },
					{ node_id: "n2", online: true, last_seen: "", canonical: "/box/demo" },
				],
			},
		]);
		mockClient.listNodes.mockResolvedValue([
			{ id: "n1", name: "本机", connected: true, capabilities: [], workspace_roots: ["/box"] },
			{ id: "n2", name: "远端", connected: true, capabilities: [], workspace_roots: ["/box"] },
		]);
		mockClient.listSessions.mockImplementation((nodeID: string) =>
			Promise.resolve(
				nodeID === "n2"
					? [
							{
								id: "s2",
								title: "远端会话",
								projectID: "p1",
								directory: "/box/demo",
								updatedAt: "2026-11-30T11:00:00Z",
							},
						]
					: [
							{
								id: "s1",
								title: "本机会话",
								projectID: "p1",
								directory: "/box/demo",
								updatedAt: "2026-11-30T10:00:00Z",
							},
						],
			),
		);
		render(
			<ProjectView
				projectKey="p1"
				onBack={vi.fn()}
				onOpenSession={vi.fn()}
				onOpenFiles={vi.fn()}
			/>,
		);
		await screen.findByText("本机会话");
		expect(await screen.findByText("远端会话")).toBeTruthy();
		fireEvent.change(screen.getByLabelText("按节点筛选会话"), { target: { value: "n2" } });
		expect(screen.queryByText("本机会话")).toBeNull();
		expect(screen.getByText("远端会话")).toBeTruthy();
	});

	it("重命名会话转发节点参数", async () => {
		render(
			<ProjectView
				projectKey="p1"
				onBack={vi.fn()}
				onOpenSession={vi.fn()}
				onOpenFiles={vi.fn()}
			/>,
		);
		await screen.findByRole("heading", { name: "演示" });
		fireEvent.click(await screen.findByLabelText("重命名会话"));
		fireEvent.change(screen.getByLabelText("会话标题"), { target: { value: "新标题" } });
		fireEvent.click(screen.getByText("保存"));
		await waitFor(() =>
			expect(mockClient.renameSession).toHaveBeenCalledWith("n1", "s1", "新标题"),
		);
	});

	it("没有在线节点时发送禁用", async () => {
		mockClient.listProjects.mockResolvedValue([
			{ ...project, nodes: [{ node_id: "n1", online: false, last_seen: "" }] },
		]);
		render(
			<ProjectView
				projectKey="p1"
				onBack={vi.fn()}
				onOpenSession={vi.fn()}
				onOpenFiles={vi.fn()}
			/>,
		);
		await screen.findByRole("heading", { name: "演示" });
		expect(screen.getByLabelText("发送任务")).toBeDisabled();
		expect(screen.getByText(/节点离线/)).toBeTruthy();
	});

	it("项目页归档行降序显示，点勾选写入偏好", async () => {
		mockClient.getPreferences.mockResolvedValue({ "session.archived.n1.s1": "1" });
		mockClient.listSessions.mockResolvedValue([
			{
				id: "s1",
				title: "修复登录",
				projectID: "p1",
				directory: "/box/demo",
				updatedAt: "2026-11-30T10:00:00Z",
			},
			{
				id: "s2",
				title: "旧会话",
				projectID: "p1",
				directory: "/box/demo",
				updatedAt: "2026-11-29T10:00:00Z",
			},
		]);
		render(
			<ProjectView
				projectKey="p1"
				onBack={vi.fn()}
				onOpenSession={vi.fn()}
				onOpenFiles={vi.fn()}
			/>,
		);
		const title = await screen.findByText("修复登录");
		await screen.findByLabelText("取消归档");
		expect(title.className).toContain("line-through");
		expect(
			screen.getAllByLabelText(/归档会话|取消归档/).map((el) => el.getAttribute("aria-label")),
		).toEqual(["归档会话", "取消归档"]);
		fireEvent.click(screen.getByLabelText("取消归档"));
		expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", "");
	});

	it("项目页归档按钮并入行尾，点它不打开会话", async () => {
		const onOpenSession = vi.fn();
		render(
			<ProjectView
				projectKey="p1"
				onBack={vi.fn()}
				onOpenSession={onOpenSession}
				onOpenFiles={vi.fn()}
			/>,
		);
		const title = await screen.findByText("修复登录");
		const archive = screen.getByLabelText("归档会话");
		expect(title.closest("button")?.compareDocumentPosition(archive) ?? 0).toBe(
			Node.DOCUMENT_POSITION_FOLLOWING,
		);
		fireEvent.click(archive);
		expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", "1");
		expect(onOpenSession).not.toHaveBeenCalled();
	});

	it("删除会话后清空归档偏好", async () => {
		mockClient.getPreferences.mockResolvedValue({ "session.archived.n1.s1": "1" });
		render(
			<ProjectView
				projectKey="p1"
				onBack={vi.fn()}
				onOpenSession={vi.fn()}
				onOpenFiles={vi.fn()}
			/>,
		);
		fireEvent.click(await screen.findByLabelText("删除会话"));
		fireEvent.click(screen.getByText("删除"));
		await waitFor(() => expect(mockClient.deleteSession).toHaveBeenCalledWith("n1", "s1"));
		await waitFor(() =>
			expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", ""),
		);
	});
});
