// @vitest-environment jsdom
import { SidebarSlotProvider } from "@lework/app-ui/sidebar-slot";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { type ReactNode, useState } from "react";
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
		getPreferences: vi.fn(),
		setPreference: vi.fn(),
		sendPrompt: vi.fn(),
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
	mockClient.getPreferences.mockResolvedValue({});
	mockClient.setPreference.mockResolvedValue(undefined);
	mockClient.sendPrompt.mockResolvedValue("ok");
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe("ControlConsole", () => {
	it("有侧栏挂载点时把会话列表挂进去，只渲染一份", async () => {
		function SlotHost({ children }: { children: ReactNode }) {
			const [element, setElement] = useState<HTMLDivElement | null>(null);
			return (
				<SidebarSlotProvider element={element}>
					<div data-testid="sidebar-slot" ref={setElement} />
					{children}
				</SidebarSlotProvider>
			);
		}

		render(
			<SlotHost>
				<ControlConsole onNewTask={vi.fn()} />
			</SlotHost>,
		);

		await screen.findByText("演示");
		expect(within(screen.getByTestId("sidebar-slot")).getByText("演示")).toBeTruthy();
		expect(screen.getAllByText("演示")).toHaveLength(1);
	});

	it("侧栏显示项目与会话，不显示节点列表", async () => {
		render(<ControlConsole onNewTask={vi.fn()} onOpenProject={vi.fn()} />);
		expect(await screen.findByText("演示")).toBeTruthy();
		expect(screen.getByText("＋ 新任务")).toBeTruthy();
		expect(screen.queryByText("Nodes")).toBeNull();
	});

	it("节点加载时显示中文占位", async () => {
		mockClient.listNodes.mockReturnValue(new Promise(() => undefined));

		render(<ControlConsole onNewTask={vi.fn()} />);

		expect(await screen.findByText("正在加载控制台…")).toBeTruthy();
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

	it("地址里的会话变化会切换当前会话", async () => {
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

		const { rerender } = render(<ControlConsole initialNodeID="n1" initialSessionID="s1" />);
		await waitFor(() => expect(mockClient.listMessages).toHaveBeenCalledWith("n1", "s1"));

		// 朗读提示条跳回原文只改地址，不经过侧栏点击。
		rerender(<ControlConsole initialNodeID="n1" initialSessionID="s2" />);

		await waitFor(() => expect(mockClient.listMessages).toHaveBeenCalledWith("n1", "s2"));
	});

	it("侧栏归档按钮写入偏好", async () => {
		render(<ControlConsole initialNodeID="n1" initialSessionID="s1" />);
		fireEvent.click(await screen.findByLabelText("归档会话"));
		await waitFor(() =>
			expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", "1"),
		);
	});

	it("已归档会话发送成功后取消归档", async () => {
		mockClient.getPreferences.mockResolvedValue({ "session.archived.n1.s1": "1" });
		mockClient.sendPrompt.mockResolvedValue("ok");
		render(<ControlConsole initialNodeID="n1" initialSessionID="s1" />);
		const input = await screen.findByPlaceholderText(/让 Agent/);
		fireEvent.change(input, { target: { value: "继续验证" } });
		fireEvent.click(screen.getByLabelText("发送"));
		await waitFor(() =>
			expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", ""),
		);
	});

	it("发送失败不取消归档", async () => {
		mockClient.getPreferences.mockResolvedValue({ "session.archived.n1.s1": "1" });
		mockClient.sendPrompt.mockRejectedValue(new Error("boom"));
		render(<ControlConsole initialNodeID="n1" initialSessionID="s1" />);
		const input = await screen.findByPlaceholderText(/让 Agent/);
		fireEvent.change(input, { target: { value: "继续验证" } });
		fireEvent.click(screen.getByLabelText("发送"));
		await waitFor(() => expect(mockClient.sendPrompt).toHaveBeenCalled());
		expect(mockClient.setPreference).not.toHaveBeenCalledWith("session.archived.n1.s1", "");
		const toggle = await screen.findByLabelText("取消归档");
		expect(toggle.getAttribute("aria-pressed")).toBe("true");
	});
});
