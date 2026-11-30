// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ControlConsole } from "./console";

const { mockClient } = vi.hoisted(() => ({
	mockClient: {
		listNodes: vi.fn(),
		listProjects: vi.fn(),
		listSessions: vi.fn(),
		listMessages: vi.fn(),
		listPermissions: vi.fn(),
		listPendingForms: vi.fn(),
		getOverview: vi.fn(),
	},
}));

vi.mock("./context", () => ({ useControlApi: () => ({ client: mockClient }) }));
vi.mock("./use-control-events", () => ({ useControlEvents: () => ({ connected: true }) }));

// jsdom 没有 matchMedia，useIsMobile 需要它。
Object.defineProperty(window, "matchMedia", {
	writable: true,
	value: (query: string) => ({
		matches: false,
		media: query,
		addEventListener: () => undefined,
		removeEventListener: () => undefined,
	}),
});

beforeEach(() => {
	mockClient.listNodes.mockResolvedValue([
		{ id: "n1", name: "本机", connected: true, capabilities: [] },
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
	mockClient.listSessions.mockResolvedValue([
		{
			id: "s1",
			title: "修复登录",
			projectID: "p1",
			directory: "/work/demo",
			updatedAt: "2026-11-30T10:00:00Z",
		},
	]);
	mockClient.listMessages.mockResolvedValue({ messages: [], next: null });
	mockClient.listPermissions.mockResolvedValue([]);
	mockClient.listPendingForms.mockResolvedValue([]);
	mockClient.getOverview.mockResolvedValue([]);
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe("ControlConsole", () => {
	it("侧栏显示项目与会话，不显示节点列表", async () => {
		render(<ControlConsole onNewTask={vi.fn()} onOpenProject={vi.fn()} />);
		expect(await screen.findByText("演示")).toBeTruthy();
		expect(screen.getByText("＋ 新任务")).toBeTruthy();
		expect(screen.queryByText("Nodes")).toBeNull();
	});

	it("选中会话会加载对应节点的消息", async () => {
		render(<ControlConsole initialNodeID="n1" initialSessionID="s1" />);
		await waitFor(() => expect(mockClient.listMessages).toHaveBeenCalledWith("n1", "s1"));
	});

	it("从侧栏点另一节点的会话会用该节点加载消息", async () => {
		mockClient.listNodes.mockResolvedValue([
			{ id: "n1", name: "本机", connected: true, capabilities: [] },
			{ id: "n2", name: "远端", connected: true, capabilities: [] },
		]);
		mockClient.listProjects.mockResolvedValue([
			{
				key: "p1",
				id: "p1",
				canonical: "/work/demo",
				alias: "演示",
				nodes: [
					{ node_id: "n1", online: true, last_seen: "" },
					{ node_id: "n2", online: true, last_seen: "" },
				],
				last_seen: "",
			},
		]);
		mockClient.listSessions.mockImplementation(async (node: string) =>
			node === "n1"
				? [
						{
							id: "s1",
							title: "修复登录",
							projectID: "p1",
							directory: "/work/demo",
							updatedAt: "2026-11-30T10:00:00Z",
						},
					]
				: [
						{
							id: "s2",
							title: "迁移脚本",
							projectID: "p1",
							directory: "/work/demo",
							updatedAt: "2026-11-30T09:00:00Z",
						},
					],
		);

		render(<ControlConsole initialNodeID="n1" initialSessionID="s1" />);
		fireEvent.click(await screen.findByText("迁移脚本"));

		await waitFor(() => expect(mockClient.listMessages).toHaveBeenCalledWith("n2", "s2"));
	});

	it("切换会话会清掉上一会话的待审批卡片", async () => {
		mockClient.listSessions.mockResolvedValue([
			{
				id: "s1",
				title: "修复登录",
				projectID: "p1",
				directory: "/work/demo",
				updatedAt: "2026-11-30T10:00:00Z",
			},
			{
				id: "s2",
				title: "写文档",
				projectID: "p1",
				directory: "/work/demo",
				updatedAt: "2026-11-29T10:00:00Z",
			},
		]);
		mockClient.listPermissions.mockImplementation(async (_node: string, session: string) =>
			session === "s1"
				? [
						{
							id: "perm-1",
							sessionID: "s1",
							action: "bash",
							resources: [],
							message: "需要执行命令",
						},
					]
				: [],
		);

		render(<ControlConsole initialNodeID="n1" initialSessionID="s1" />);
		expect(await screen.findByText("需要执行命令")).toBeTruthy();

		fireEvent.click(screen.getByText("写文档"));

		await waitFor(() => expect(screen.queryByText("需要执行命令")).toBeNull());
	});
});
