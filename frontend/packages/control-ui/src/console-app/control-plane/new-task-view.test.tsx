// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { NewTaskView } from "./new-task-view";

const { mockClient } = vi.hoisted(() => ({
	mockClient: {
		listNodes: vi.fn(),
		listProjects: vi.fn(),
		listSessions: vi.fn(),
		getOverview: vi.fn(),
		createSession: vi.fn(),
		sendPrompt: vi.fn(),
		uploadFile: vi.fn(),
		createProject: vi.fn(),
		getPreferences: vi.fn(),
		setPreference: vi.fn(),
	},
}));

vi.mock("../../context", () => ({ useControlApi: () => ({ client: mockClient }) }));

beforeEach(() => {
	window.localStorage.clear();
	mockClient.listNodes.mockResolvedValue([
		{ id: "n1", name: "本机", connected: true, capabilities: [], workspace_roots: ["/work/demo"] },
	]);
	mockClient.listProjects.mockResolvedValue([
		{
			key: "p1",
			id: "p1",
			canonical: "/work/demo",
			alias: "演示",
			nodes: [{ node_id: "n1", online: true, last_seen: "" }],
			last_seen: "",
		},
	]);
	mockClient.listSessions.mockResolvedValue([]);
	mockClient.getOverview.mockResolvedValue([]);
	mockClient.createSession.mockResolvedValue({ id: "s1", directory: "/work/demo" });
	mockClient.sendPrompt.mockResolvedValue("ok");
	mockClient.getPreferences.mockResolvedValue({});
	mockClient.setPreference.mockResolvedValue(undefined);
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe("NewTaskView", () => {
	it("默认落到我的目录，发送后打开会话", async () => {
		const onOpenSession = vi.fn();
		render(<NewTaskView onOpenSession={onOpenSession} />);

		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "本机" });
		fireEvent.change(screen.getByLabelText("任务内容"), { target: { value: "修复登录" } });
		fireEvent.click(screen.getByLabelText("发送任务"));

		await waitFor(() => expect(onOpenSession).toHaveBeenCalledWith("n1", "s1"));
		expect(mockClient.createSession).toHaveBeenCalledWith("n1", "/work/demo", undefined);
	});

	it("选择项目后使用该项目的目录", async () => {
		mockClient.listProjects.mockResolvedValue([
			{
				key: "p1",
				id: "p1",
				canonical: "/work/demo",
				nodes: [{ node_id: "n1", online: true, last_seen: "", canonical: "/box/demo" }],
				last_seen: "",
			},
		]);
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "本机" });
		await screen.findByRole("option", { name: "demo" });
		fireEvent.change(screen.getByLabelText("选择项目"), { target: { value: "p1" } });
		fireEvent.change(screen.getByLabelText("任务内容"), { target: { value: "x" } });
		fireEvent.click(screen.getByLabelText("发送任务"));
		await waitFor(() =>
			expect(mockClient.createSession).toHaveBeenCalledWith("n1", "/box/demo", undefined),
		);
	});

	it("进入时定位到已设为默认的项目", async () => {
		mockClient.getPreferences.mockResolvedValue({ "newtask.project": "p1" });
		mockClient.listProjects.mockResolvedValue([
			{
				key: "p1",
				id: "p1",
				canonical: "/work/demo",
				nodes: [{ node_id: "n1", online: true, last_seen: "", canonical: "/box/demo" }],
				last_seen: "",
			},
		]);
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "demo" });
		await waitFor(() => expect(screen.getByLabelText("选择项目")).toHaveValue("p1"));
		fireEvent.change(screen.getByLabelText("任务内容"), { target: { value: "x" } });
		fireEvent.click(screen.getByLabelText("发送任务"));
		await waitFor(() =>
			expect(mockClient.createSession).toHaveBeenCalledWith("n1", "/box/demo", undefined),
		);
	});

	it("重新进入时恢复上次选择的电脑与项目", async () => {
		mockClient.listNodes.mockResolvedValue([
			{
				id: "n1",
				name: "本机",
				connected: true,
				capabilities: [],
				workspace_roots: ["/work/demo"],
			},
			{
				id: "n2",
				name: "远端",
				connected: true,
				capabilities: [],
				workspace_roots: ["/work/remote"],
			},
		]);
		mockClient.listProjects.mockResolvedValue([
			{
				key: "p2",
				id: "p2",
				canonical: "/work/remote",
				alias: "远端项目",
				nodes: [{ node_id: "n2", online: true, last_seen: "" }],
				last_seen: "",
			},
		]);
		window.localStorage.setItem(
			"lework-newtask-target",
			JSON.stringify({ nodeID: "n2", projectKey: "p2" }),
		);

		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByRole("option", { name: "远端项目" });
		await waitFor(() => expect(screen.getByLabelText("选择电脑")).toHaveValue("n2"));
		expect(screen.getByLabelText("选择项目")).toHaveValue("p2");
	});

	it("切换电脑与项目后写入本地记录", async () => {
		mockClient.listNodes.mockResolvedValue([
			{
				id: "n1",
				name: "本机",
				connected: true,
				capabilities: [],
				workspace_roots: ["/work/demo"],
			},
			{
				id: "n2",
				name: "远端",
				connected: true,
				capabilities: [],
				workspace_roots: ["/work/remote"],
			},
		]);
		mockClient.listProjects.mockResolvedValue([
			{
				key: "p2",
				id: "p2",
				canonical: "/work/remote",
				alias: "远端项目",
				nodes: [{ node_id: "n2", online: true, last_seen: "" }],
				last_seen: "",
			},
		]);

		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByRole("option", { name: "远端" });
		fireEvent.change(screen.getByLabelText("选择电脑"), { target: { value: "n2" } });
		await waitFor(() =>
			expect(JSON.parse(window.localStorage.getItem("lework-newtask-target") ?? "null")).toEqual({
				nodeID: "n2",
				projectKey: "",
			}),
		);
		fireEvent.change(screen.getByLabelText("选择项目"), { target: { value: "p2" } });
		await waitFor(() =>
			expect(JSON.parse(window.localStorage.getItem("lework-newtask-target") ?? "null")).toEqual({
				nodeID: "n2",
				projectKey: "p2",
			}),
		);
	});

	it("设为默认后写入偏好并显示已设置", async () => {
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "演示" });
		fireEvent.change(screen.getByLabelText("选择项目"), { target: { value: "p1" } });
		fireEvent.click(screen.getByText("设为默认"));
		await waitFor(() =>
			expect(mockClient.setPreference).toHaveBeenCalledWith("newtask.project", "p1"),
		);
		expect(await screen.findByText("已设为默认")).toBeTruthy();
	});

	it("新建项目后用返回的 canonical 发送", async () => {
		mockClient.createProject.mockResolvedValue({ canonical: "/work/demo/new" });
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "本机" });
		fireEvent.change(screen.getByLabelText("选择项目"), { target: { value: "__new__" } });
		fireEvent.change(screen.getByLabelText("项目名"), { target: { value: "new" } });
		fireEvent.click(screen.getByText("创建"));
		await waitFor(() => expect(mockClient.createProject).toHaveBeenCalledWith("n1", "new"));
		await waitFor(() => expect(screen.queryByLabelText("项目名")).toBeNull());
		fireEvent.change(screen.getByLabelText("任务内容"), { target: { value: "x" } });
		fireEvent.click(screen.getByLabelText("发送任务"));
		await waitFor(() =>
			expect(mockClient.createSession).toHaveBeenCalledWith("n1", "/work/demo/new", undefined),
		);
	});

	it("单个请求失败不阻塞发送", async () => {
		mockClient.listProjects.mockRejectedValue(new Error("projects down"));
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "本机" });
		expect(await screen.findByText("projects down")).toBeTruthy();
		fireEvent.change(screen.getByLabelText("任务内容"), { target: { value: "x" } });
		fireEvent.click(screen.getByLabelText("发送任务"));
		await waitFor(() =>
			expect(mockClient.createSession).toHaveBeenCalledWith("n1", "/work/demo", undefined),
		);
	});

	it("请求失败时指标显示 —，不显示假 0", async () => {
		mockClient.listProjects.mockRejectedValue(new Error("projects down"));
		render(<NewTaskView onOpenSession={vi.fn()} />);

		await screen.findByText("projects down");

		const projectsStat = Array.from(screen.getAllByText("项目")).find((element) =>
			element.classList.contains("lework-stat-label"),
		)?.parentElement;
		expect(projectsStat?.textContent).toContain("—");
		expect(projectsStat?.textContent).not.toContain("0");
		expect(screen.getByText("1/1")).toBeTruthy();
	});

	it("我的目录升级到最深项目", async () => {
		mockClient.listNodes.mockResolvedValue([
			{
				id: "n1",
				name: "本机",
				connected: true,
				capabilities: [],
				workspace_roots: ["/work/demo/sub"],
			},
		]);
		mockClient.listProjects.mockResolvedValue([
			{
				key: "outer",
				id: "outer",
				canonical: "/work",
				nodes: [{ node_id: "n1", online: true, last_seen: "" }],
				last_seen: "",
			},
			{
				key: "inner",
				id: "inner",
				canonical: "/work/demo",
				nodes: [{ node_id: "n1", online: true, last_seen: "" }],
				last_seen: "",
			},
		]);
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "本机" });
		await screen.findByRole("option", { name: "demo" });
		fireEvent.change(screen.getByLabelText("任务内容"), { target: { value: "x" } });
		fireEvent.click(screen.getByLabelText("发送任务"));
		await waitFor(() =>
			expect(mockClient.createSession).toHaveBeenCalledWith("n1", "/work/demo", undefined),
		);
	});

	it("最近任务归档后加删除线并写入偏好", async () => {
		mockClient.listSessions.mockResolvedValue([
			{
				id: "s1",
				title: "修复登录",
				projectID: "p1",
				directory: "/work/demo",
				updatedAt: "2026-11-30T10:00:00Z",
			},
		]);
		mockClient.getPreferences.mockResolvedValue({ "session.archived.n1.s1": "1" });
		render(<NewTaskView onOpenSession={vi.fn()} />);
		const title = await screen.findByText("修复登录");
		expect(title.className).toContain("line-through");
		fireEvent.click(screen.getByLabelText("取消归档"));
		expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", "");
	});

	it("最近任务的归档按钮不打开会话", async () => {
		const onOpenSession = vi.fn();
		mockClient.listSessions.mockResolvedValue([
			{
				id: "s1",
				title: "修复登录",
				projectID: "p1",
				directory: "/work/demo",
				updatedAt: "2026-11-30T10:00:00Z",
			},
		]);
		render(<NewTaskView onOpenSession={onOpenSession} />);
		const title = await screen.findByText("修复登录");
		const archive = screen.getByLabelText("归档会话");
		expect(title.closest("button")?.compareDocumentPosition(archive) ?? 0).toBe(
			Node.DOCUMENT_POSITION_FOLLOWING,
		);
		fireEvent.click(archive);
		expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", "1");
		expect(onOpenSession).not.toHaveBeenCalled();
	});

	it("最近任务未归档在前，归档行仍可打开", async () => {
		const onOpenSession = vi.fn();
		mockClient.listSessions.mockResolvedValue([
			{
				id: "s1",
				title: "旧会话",
				projectID: "p1",
				directory: "/work/demo",
				updatedAt: "2026-11-29T10:00:00Z",
			},
			{
				id: "s2",
				title: "新会话",
				projectID: "p1",
				directory: "/work/demo",
				updatedAt: "2026-11-30T10:00:00Z",
			},
		]);
		mockClient.getPreferences.mockResolvedValue({ "session.archived.n1.s2": "1" });
		render(<NewTaskView onOpenSession={onOpenSession} />);
		await screen.findByText("旧会话");
		expect(
			screen.getAllByLabelText(/归档会话|取消归档/).map((el) => el.getAttribute("aria-label")),
		).toEqual(["归档会话", "取消归档"]);
		fireEvent.click(screen.getByText("新会话"));
		expect(onOpenSession).toHaveBeenCalledWith("n1", "s2");
	});

	it("离线节点不可选，发送禁用", async () => {
		mockClient.listNodes.mockResolvedValue([
			{ id: "n1", name: "本机", connected: false, capabilities: [] },
		]);
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("新任务");
		await screen.findByRole("option", { name: "本机" });
		expect(screen.getByLabelText("发送任务")).toBeDisabled();
		expect(screen.getByText(/没有可用的电脑/)).toBeTruthy();
		expect(mockClient.createSession).not.toHaveBeenCalled();
	});

	it("归档后行留在原位，重新进入才重排", async () => {
		mockClient.listSessions.mockResolvedValue([
			{
				id: "s1",
				title: "新会话",
				projectID: "p1",
				directory: "/work/demo",
				updatedAt: "2026-11-30T10:00:00Z",
			},
			{
				id: "s2",
				title: "旧会话",
				projectID: "p1",
				directory: "/work/demo",
				updatedAt: "2026-11-29T10:00:00Z",
			},
		]);
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("新会话");
		const labels = () =>
			screen.getAllByLabelText(/归档会话|取消归档/).map((el) => el.getAttribute("aria-label"));

		expect(labels()).toEqual(["归档会话", "归档会话"]);
		fireEvent.click(screen.getAllByLabelText("归档会话")[0]!);
		await waitFor(() =>
			expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", "1"),
		);
		expect(labels()).toEqual(["取消归档", "归档会话"]);
		expect(screen.getByText("新会话").className).toContain("line-through");
	});
	it("最近会话展示所属项目名称", async () => {
		mockClient.listSessions.mockResolvedValue([
			{
				id: "s1",
				title: "修复登录",
				projectID: "p1",
				directory: "/work/demo",
				updatedAt: "2026-11-30T10:00:00Z",
			},
		]);
		render(<NewTaskView onOpenSession={vi.fn()} />);
		const title = await screen.findByText("修复登录");
		expect(title.closest(".lework-card")?.textContent).toContain("演示");
	});

	it("最近会话可以加载更多", async () => {
		mockClient.listSessions.mockResolvedValue(
			Array.from({ length: 10 }, (_, index) => ({
				id: `s${index + 1}`,
				title: `会话${index + 1}`,
				projectID: "p1",
				directory: "/work/demo",
				updatedAt: `2026-11-${String(30 - index).padStart(2, "0")}T10:00:00Z`,
			})),
		);
		render(<NewTaskView onOpenSession={vi.fn()} />);
		await screen.findByText("会话1");
		expect(screen.queryByText("会话9")).toBeNull();
		fireEvent.click(screen.getByText("加载更多"));
		expect(await screen.findByText("会话9")).toBeTruthy();
		expect(screen.getByText("会话10")).toBeTruthy();
		expect(screen.queryByText("加载更多")).toBeNull();
	});
});
