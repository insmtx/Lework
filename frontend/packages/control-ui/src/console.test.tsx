// @vitest-environment jsdom
import type { AppNavigation } from "@lework/app-ui";
import { SidebarSlotProvider } from "@lework/app-ui/sidebar-slot";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { type ReactNode, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ControlConsole, type ControlConsoleProps } from "./console";
import { ConsoleSidebarBridge } from "./console-app/console-sidebar";
import { ConsoleWorkspaceProvider } from "./console-app/workspace-provider";
import type { ContentPart, ControlEvent, Message } from "./types";

const { mockClient, eventEmitter } = vi.hoisted(() => ({
	mockClient: {
		listNodes: vi.fn(),
		listProjects: vi.fn(),
		listSessions: vi.fn(),
		listMessages: vi.fn(),
		listPermissions: vi.fn(),
		listPendingForms: vi.fn(),
		listSessionQueue: vi.fn(),
		getUsageSession: vi.fn(),
		getOverview: vi.fn(),
		getPreferences: vi.fn(),
		setPreference: vi.fn(),
		sendPrompt: vi.fn(),
	},
	eventEmitter: {
		onEvent: null as ((event: ControlEvent) => void) | null,
		onResync: null as (() => void) | null,
		connected: true,
	},
}));

vi.mock("./context", () => ({ useControlApi: () => ({ client: mockClient }) }));
vi.mock("./use-control-events", () => ({
	useControlEvents: (onEvent: (event: ControlEvent) => void, onResync: () => void) => {
		eventEmitter.onEvent = onEvent;
		eventEmitter.onResync = onResync;
		return { connected: eventEmitter.connected };
	},
}));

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

function makeNav(currentPath = "/workspaces/console"): AppNavigation {
	return {
		currentPath,
		goToRoute: vi.fn(),
		goToPath: vi.fn(),
		replacePath: vi.fn(),
	};
}

function SlotHost({ children }: { children: ReactNode }) {
	const [element, setElement] = useState<HTMLDivElement | null>(null);
	return (
		<SidebarSlotProvider element={element} collapsed={false} toggle={() => undefined}>
			<div data-testid="sidebar-slot" ref={setElement} />
			{children}
		</SidebarSlotProvider>
	);
}

function consoleTree(props: ControlConsoleProps = {}, nav = makeNav()) {
	return (
		<ConsoleWorkspaceProvider navigation={nav}>
			<SlotHost>
				<ConsoleSidebarBridge />
				<ControlConsole {...props} />
			</SlotHost>
		</ConsoleWorkspaceProvider>
	);
}

function renderConsole(props: ControlConsoleProps = {}, nav = makeNav()) {
	return render(consoleTree(props, nav));
}

function toolMessage(command: string, timing?: ContentPart["timing"]): Message {
	return {
		id: "m1",
		role: "assistant",
		parts: [
			{
				type: "tool",
				tool: "bash",
				callID: "c1",
				state: { status: "completed", input: { command } },
				...(timing ? { timing } : {}),
			},
		],
	};
}

function derivedToolEvent(overrides: Partial<ControlEvent> = {}): ControlEvent {
	return {
		node_id: "n1",
		session_id: "s1",
		seq: 1,
		type: "session.tool.called",
		data: {},
		time: "2026-11-30T10:00:00Z",
		timing: {
			kind: "tool",
			id: "c1",
			status: "completed",
			duration_ms: 1500,
			source: "derived",
		},
		...overrides,
	};
}

function emitEvent(event: ControlEvent) {
	act(() => eventEmitter.onEvent?.(event));
}

beforeEach(() => {
	localStorage.clear();
	eventEmitter.onEvent = null;
	eventEmitter.onResync = null;
	eventEmitter.connected = true;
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
	mockClient.listSessionQueue.mockResolvedValue([]);
	mockClient.getUsageSession.mockResolvedValue(null);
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
		renderConsole();

		await screen.findByText("演示");
		expect(within(screen.getByTestId("sidebar-slot")).getByText("演示")).toBeTruthy();
		expect(screen.getAllByText("演示")).toHaveLength(1);
	});

	it("侧栏显示最近会话，不重复新任务和节点列表", async () => {
		renderConsole();
		expect(await screen.findByText("演示")).toBeTruthy();
		expect(screen.getByText("最近会话")).toBeTruthy();
		expect(screen.queryByText("＋ 新任务")).toBeNull();
		expect(screen.queryByText("Nodes")).toBeNull();
	});

	it("节点加载时显示中文占位", async () => {
		mockClient.listNodes.mockReturnValue(new Promise(() => undefined));

		renderConsole();

		expect(await screen.findByText("正在加载控制台…")).toBeTruthy();
	});

	it("选中会话会加载对应节点的消息", async () => {
		renderConsole({ initialNodeID: "n1", initialSessionID: "s1" });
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

		renderConsole({ initialNodeID: "n1", initialSessionID: "s1" });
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

		renderConsole({ initialNodeID: "n1", initialSessionID: "s1" });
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

		const { rerender } = renderConsole({ initialNodeID: "n1", initialSessionID: "s1" });
		await waitFor(() => expect(mockClient.listMessages).toHaveBeenCalledWith("n1", "s1"));

		// 朗读提示条跳回原文只改地址，不经过侧栏点击。
		rerender(consoleTree({ initialNodeID: "n1", initialSessionID: "s2" }));

		await waitFor(() => expect(mockClient.listMessages).toHaveBeenCalledWith("n1", "s2"));
	});

	it("侧栏归档按钮写入偏好", async () => {
		renderConsole({ initialNodeID: "n1", initialSessionID: "s1" });
		const sidebar = await screen.findByTestId("sidebar-slot");
		fireEvent.click(await within(sidebar).findByLabelText("归档会话"));
		await waitFor(() =>
			expect(mockClient.setPreference).toHaveBeenCalledWith("session.archived.n1.s1", "1"),
		);
	});

	it("已归档会话发送成功后取消归档", async () => {
		mockClient.getPreferences.mockResolvedValue({ "session.archived.n1.s1": "1" });
		mockClient.sendPrompt.mockResolvedValue("ok");
		renderConsole({ initialNodeID: "n1", initialSessionID: "s1" });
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
		renderConsole({ initialNodeID: "n1", initialSessionID: "s1" });
		const input = await screen.findByPlaceholderText(/让 Agent/);
		fireEvent.change(input, { target: { value: "继续验证" } });
		fireEvent.click(screen.getByLabelText("发送"));
		await waitFor(() => expect(mockClient.sendPrompt).toHaveBeenCalled());
		expect(mockClient.setPreference).not.toHaveBeenCalledWith("session.archived.n1.s1", "");
		const sidebar = screen.getByTestId("sidebar-slot");
		const toggle = await within(sidebar).findByLabelText("取消归档");
		expect(toggle.getAttribute("aria-pressed")).toBe("true");
	});
});

describe("ControlConsole live timing", () => {
	it("当前会话事件携带 derived timing 时叠加到无 timing 的消息快照", async () => {
		const snapshot = [toolMessage("pnpm test")];
		mockClient.listMessages.mockResolvedValue({ messages: snapshot, next: null });
		renderConsole({ initialNodeID: "n1", initialSessionID: "s1" });

		expect(await screen.findByText("pnpm test")).toBeTruthy();
		expect(screen.queryByText("1.5s")).toBeNull();

		emitEvent(derivedToolEvent());
		expect(await screen.findByText("1.5s")).toBeTruthy();

		// 事件触发的同会话快照刷新返回的仍是无 timing 消息，derived 耗时要保留。
		await waitFor(() => expect(mockClient.listMessages.mock.calls.length).toBeGreaterThan(1));
		expect(screen.getByText("1.5s")).toBeTruthy();
	});

	it("快照返回的 engine timing 覆盖实时 derived timing", async () => {
		let snapshot = [toolMessage("pnpm test")];
		mockClient.listMessages.mockImplementation(async () => ({
			messages: snapshot,
			next: null,
		}));
		renderConsole({ initialNodeID: "n1", initialSessionID: "s1" });

		expect(await screen.findByText("pnpm test")).toBeTruthy();
		emitEvent(derivedToolEvent());
		expect(await screen.findByText("1.5s")).toBeTruthy();

		snapshot = [
			toolMessage("pnpm test", {
				kind: "tool",
				id: "c1",
				status: "completed",
				duration_ms: 2500,
				source: "engine",
			}),
		];
		fireEvent.click(within(screen.getByRole("main")).getByLabelText("刷新会话"));

		expect(await screen.findByText("2.5s")).toBeTruthy();
		expect(screen.queryByText("1.5s")).toBeNull();
	});

	it("切换会话后清空实时 timing", async () => {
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
		mockClient.listMessages.mockImplementation(async (_node: string, session: string) => ({
			messages: [toolMessage(session === "s1" ? "pnpm test" : "pnpm build")],
			next: null,
		}));
		renderConsole({ initialNodeID: "n1", initialSessionID: "s1" });

		expect(await screen.findByText("pnpm test")).toBeTruthy();
		emitEvent(derivedToolEvent());
		expect(await screen.findByText("1.5s")).toBeTruthy();

		fireEvent.click(screen.getByText("写文档"));
		expect(await screen.findByText("pnpm build")).toBeTruthy();
		await waitFor(() => expect(screen.queryByText("1.5s")).toBeNull());
	});

	it("resync 后清空实时 timing", async () => {
		mockClient.listMessages.mockResolvedValue({
			messages: [toolMessage("pnpm test")],
			next: null,
		});
		renderConsole({ initialNodeID: "n1", initialSessionID: "s1" });

		expect(await screen.findByText("pnpm test")).toBeTruthy();
		emitEvent(derivedToolEvent());
		expect(await screen.findByText("1.5s")).toBeTruthy();

		const callsBefore = mockClient.listMessages.mock.calls.length;
		act(() => eventEmitter.onResync?.());

		await waitFor(() =>
			expect(mockClient.listMessages.mock.calls.length).toBeGreaterThan(callsBefore),
		);
		await waitFor(() => expect(screen.queryByText("1.5s")).toBeNull());
		expect(screen.getByText("pnpm test")).toBeTruthy();
	});
});
