// @vitest-environment jsdom
import type { AppNavigation } from "@lework/app-ui";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useEffect } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { persistSelection } from "../sessions/selection-storage";
import type { ControlEvent } from "../types";
import { ConsoleWorkspaceProvider, useConsoleWorkspace } from "./workspace-provider";

const { mockClient, emitter } = vi.hoisted(() => ({
	mockClient: {
		listNodes: vi.fn(),
		listProjects: vi.fn(),
		listSessions: vi.fn(),
		getOverview: vi.fn(),
		getPreferences: vi.fn(),
		setPreference: vi.fn(),
	},
	emitter: {
		onEvent: null as ((event: ControlEvent) => void) | null,
		connected: true,
	},
}));

vi.mock("../context", () => ({ useControlApi: () => ({ client: mockClient }) }));
vi.mock("../use-control-events", () => ({
	useControlEvents: (onEvent: (event: ControlEvent) => void) => {
		emitter.onEvent = onEvent;
		return { connected: emitter.connected };
	},
}));

function makeNav(currentPath = "/workspaces/console"): AppNavigation {
	return {
		currentPath,
		goToRoute: vi.fn(),
		goToPath: vi.fn(),
		replacePath: vi.fn(),
	};
}

/** Harness 按 ControlConsole 的方式在 effect 里同步 URL 选中。 */
function Harness({ nodeID, sessionID }: { nodeID?: string; sessionID?: string }) {
	const workspace = useConsoleWorkspace();
	useEffect(() => {
		workspace.syncRouteSelection(nodeID, sessionID);
	}, [nodeID, sessionID, workspace.syncRouteSelection]);
	return (
		<div>
			<span data-testid="selection">
				{workspace.selection
					? `${workspace.selection.nodeID}/${workspace.selection.sessionID}`
					: "none"}
			</span>
			<span data-testid="session-count">{workspace.sessions.length}</span>
			<button type="button" onClick={() => workspace.selectSession("n1", "s1")}>
				选 s1
			</button>
		</div>
	);
}

function renderProvider(nav: AppNavigation, nodeID?: string, sessionID?: string) {
	return render(
		<ConsoleWorkspaceProvider navigation={nav}>
			<Harness nodeID={nodeID} sessionID={sessionID} />
		</ConsoleWorkspaceProvider>,
	);
}

beforeEach(() => {
	localStorage.clear();
	emitter.onEvent = null;
	emitter.connected = true;
	mockClient.listNodes.mockResolvedValue([
		{ id: "n1", name: "本机", connected: true, capabilities: [] },
	]);
	mockClient.listProjects.mockResolvedValue([]);
	mockClient.listSessions.mockResolvedValue([
		{
			id: "s1",
			title: "修复登录",
			directory: "/work/demo",
			updatedAt: "2026-11-30T10:00:00Z",
		},
		{
			id: "s2",
			title: "写文档",
			directory: "/work/demo",
			updatedAt: "2026-11-29T10:00:00Z",
		},
	]);
	mockClient.getOverview.mockResolvedValue([]);
	mockClient.getPreferences.mockResolvedValue({});
	mockClient.setPreference.mockResolvedValue(undefined);
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe("ConsoleWorkspaceProvider", () => {
	it("URL 选中优先于持久化选中", async () => {
		persistSelection({ nodeID: "n1", sessionID: "s2" });

		renderProvider(makeNav(), "n1", "s1");

		await waitFor(() => expect(screen.getByTestId("selection").textContent).toBe("n1/s1"));
	});

	it("从新任务页跳转时 URL 选中不会被旧持久化选中覆盖", async () => {
		persistSelection({ nodeID: "n1", sessionID: "s2" });
		const nav = makeNav("/chat");

		const tree = (path: string, nodeID?: string, sessionID?: string) => (
			<ConsoleWorkspaceProvider navigation={{ ...nav, currentPath: path }}>
				<Harness nodeID={nodeID} sessionID={sessionID} />
			</ConsoleWorkspaceProvider>
		);
		const { rerender } = render(tree("/chat"));
		await waitFor(() => expect(screen.getByTestId("selection").textContent).toBe("n1/s2"));
		await waitFor(() => expect(screen.getByTestId("session-count").textContent).toBe("2"));

		// 新会话刚创建，列表要等下一次拉取才包含它。
		mockClient.listSessions.mockResolvedValue([
			{ id: "s1", title: "修复登录", directory: "/work/demo", updatedAt: "2026-11-30T10:00:00Z" },
			{ id: "s2", title: "写文档", directory: "/work/demo", updatedAt: "2026-11-29T10:00:00Z" },
			{ id: "s3", title: "新任务", directory: "/work/demo", updatedAt: "2026-12-01T10:00:00Z" },
		]);
		rerender(tree("/workspaces/console", "n1", "s3"));

		await waitFor(() => expect(screen.getByTestId("selection").textContent).toBe("n1/s3"));
		expect(nav.replacePath).not.toHaveBeenCalledWith("/workspaces/console?node=n1&session=s2");
	});

	it("控制台内选会话只替换地址", async () => {
		const nav = makeNav();
		renderProvider(nav, "n1", "s2");

		fireEvent.click(screen.getByText("选 s1"));

		await waitFor(() =>
			expect(nav.replacePath).toHaveBeenCalledWith("/workspaces/console?node=n1&session=s1"),
		);
		expect(nav.goToPath).not.toHaveBeenCalled();
	});

	it("其它页面选会话会进入控制台", async () => {
		const nav = makeNav("/nodes");
		renderProvider(nav, "n1", "s2");

		fireEvent.click(screen.getByText("选 s1"));

		expect(nav.goToPath).toHaveBeenCalledWith("/workspaces/console?node=n1&session=s1");
	});

	it("会话已消失时清空选中", async () => {
		persistSelection({ nodeID: "n1", sessionID: "gone" });

		renderProvider(makeNav());

		await waitFor(() => expect(screen.getByTestId("selection").textContent).toBe("none"));
	});

	it("把事件分发给订阅者并刷新会话列表", async () => {
		const listener = vi.fn();
		function Subscribe() {
			const workspace = useConsoleWorkspace();
			workspace.events.subscribe(listener);
			return null;
		}
		render(
			<ConsoleWorkspaceProvider navigation={makeNav()}>
				<Subscribe />
			</ConsoleWorkspaceProvider>,
		);

		await waitFor(() => expect(emitter.onEvent).not.toBeNull());
		await waitFor(() => expect(mockClient.listSessions).toHaveBeenCalled());
		const before = mockClient.listSessions.mock.calls.length;

		act(() => {
			emitter.onEvent?.({ type: "session.updated", session_id: "s1" } as ControlEvent);
		});

		expect(listener).toHaveBeenCalled();
		await waitFor(() => expect(mockClient.listSessions.mock.calls.length).toBeGreaterThan(before));
	});
});
