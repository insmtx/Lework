// @vitest-environment jsdom
import { ApiError } from "@lework/api";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { NodesView } from "./nodes-view";
import { PendingView } from "./pending-view";
import { WorkspacesView } from "./workspaces-view";

const { mockClient } = vi.hoisted(() => ({
	mockClient: {
		listProjects: vi.fn(),
		listNodes: vi.fn(),
		getOverview: vi.fn(),
		listNodeForms: vi.fn(),
		setProjectPrimaryNode: vi.fn(),
		setProjectArchived: vi.fn(),
		claimPreview: vi.fn(),
		claimConfirm: vi.fn(),
		setNodeColor: vi.fn(),
		renameNode: vi.fn(),
		getNodeHealth: vi.fn(),
	},
}));

vi.mock("../../context", () => ({
	useControlApi: () => ({ client: mockClient }),
}));

beforeEach(() => {
	mockClient.listProjects.mockResolvedValue([]);
	mockClient.listNodes.mockResolvedValue([]);
	mockClient.getOverview.mockResolvedValue([]);
	mockClient.listNodeForms.mockResolvedValue([]);
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe("WorkspacesView", () => {
	it("shows the empty state and opens the nodes page", async () => {
		const onOpenWorkspace = vi.fn();
		const onOpenNodes = vi.fn();

		render(<WorkspacesView onOpenWorkspace={onOpenWorkspace} onOpenNodes={onOpenNodes} />);

		expect(await screen.findByText("还没有项目")).toBeTruthy();
		fireEvent.click(screen.getByText("管理节点"));
		expect(onOpenNodes).toHaveBeenCalledOnce();
	});

	it("opens a workspace by key", async () => {
		mockClient.listProjects.mockResolvedValue([
			{
				key: "proj-1",
				id: "p1",
				canonical: "/work/demo",
				nodes: [{ node_id: "node-1", online: true, last_seen: "2026-11-24T00:00:00Z" }],
				last_seen: "2026-11-24T00:00:00Z",
				activity: { session_count: 3, recent_title: "修复登录" },
			},
		]);
		mockClient.listNodes.mockResolvedValue([{ id: "node-1", name: "本机", connected: true }]);
		const onOpenWorkspace = vi.fn();

		render(<WorkspacesView onOpenWorkspace={onOpenWorkspace} onOpenNodes={vi.fn()} />);

		await screen.findByText("demo");
		expect(screen.getByText("3 个会话")).toBeTruthy();
		fireEvent.click(screen.getByText("打开"));

		expect(onOpenWorkspace).toHaveBeenCalledWith("proj-1");
	});

	it("opens the project file page from the secondary action", async () => {
		mockClient.listProjects.mockResolvedValue([
			{
				key: "proj-1",
				id: "p1",
				canonical: "/work/demo",
				nodes: [{ node_id: "node-1", online: true, last_seen: "2026-11-24T00:00:00Z" }],
				last_seen: "2026-11-24T00:00:00Z",
			},
		]);
		mockClient.listNodes.mockResolvedValue([{ id: "node-1", name: "本机", connected: true }]);
		const onBrowseWorkspace = vi.fn();

		render(
			<WorkspacesView
				onOpenWorkspace={vi.fn()}
				onOpenNodes={vi.fn()}
				onBrowseWorkspace={onBrowseWorkspace}
			/>,
		);

		await screen.findByText("demo");
		fireEvent.click(screen.getByText("文件"));

		expect(onBrowseWorkspace).toHaveBeenCalledWith("proj-1");
	});

	it("hides the file action when the host does not wire it", async () => {
		mockClient.listProjects.mockResolvedValue([
			{
				key: "proj-1",
				id: "p1",
				canonical: "/work/demo",
				nodes: [{ node_id: "node-1", online: true, last_seen: "2026-11-24T00:00:00Z" }],
				last_seen: "2026-11-24T00:00:00Z",
			},
		]);

		render(<WorkspacesView onOpenWorkspace={vi.fn()} onOpenNodes={vi.fn()} />);

		await screen.findByText("demo");
		expect(screen.queryByText("文件")).toBeNull();
	});

	it("filters projects by search query and status", async () => {
		mockClient.listProjects.mockResolvedValue([
			{
				key: "proj-1",
				id: "p1",
				canonical: "/work/demo",
				nodes: [{ node_id: "node-1", online: true, last_seen: "2026-11-24T00:00:00Z" }],
				last_seen: "2026-11-24T00:00:00Z",
				activity: { session_count: 1, recent_title: "修复登录" },
			},
			{
				key: "proj-2",
				id: "p2",
				canonical: "/work/other",
				nodes: [{ node_id: "node-1", online: false, last_seen: "2026-11-24T00:00:00Z" }],
				last_seen: "2026-11-24T00:00:00Z",
			},
		]);
		mockClient.listNodes.mockResolvedValue([{ id: "node-1", name: "本机", connected: true }]);

		render(<WorkspacesView onOpenWorkspace={vi.fn()} onOpenNodes={vi.fn()} />);

		await screen.findByText("demo");
		fireEvent.change(screen.getByLabelText("搜索项目"), { target: { value: "修复登录" } });
		expect(screen.getByText("demo")).toBeTruthy();
		expect(screen.queryByText("other")).toBeNull();

		fireEvent.change(screen.getByLabelText("搜索项目"), { target: { value: "" } });
		fireEvent.click(screen.getByText("离线"));
		expect(screen.queryByText("demo")).toBeNull();
		expect(screen.getByText("other")).toBeTruthy();
	});

	it("归档项目调用接口并移入已归档分区", async () => {
		mockClient.listProjects.mockResolvedValue([
			{
				key: "proj-1",
				id: "p1",
				canonical: "/work/demo",
				archived: true,
				nodes: [{ node_id: "node-1", online: true, last_seen: "2026-11-24T00:00:00Z" }],
				last_seen: "2026-11-24T00:00:00Z",
			},
			{
				key: "proj-2",
				id: "p2",
				canonical: "/work/live",
				nodes: [{ node_id: "node-1", online: true, last_seen: "2026-11-24T00:00:00Z" }],
				last_seen: "2026-11-24T00:00:00Z",
			},
		]);
		mockClient.setProjectArchived.mockResolvedValue(null);

		render(<WorkspacesView onOpenWorkspace={vi.fn()} onOpenNodes={vi.fn()} />);

		await screen.findByText("live");
		expect(screen.getByText("已归档 (1)")).toBeTruthy();
		expect(screen.getByText("已归档", { selector: "span" })).toBeTruthy();
		fireEvent.click(screen.getByLabelText("取消归档项目"));

		await waitFor(() =>
			expect(mockClient.setProjectArchived).toHaveBeenCalledWith("proj-1", false),
		);
		await waitFor(() => expect(screen.queryByText("已归档 (1)")).toBeNull());
	});
});

describe("NodesView", () => {
	it("opens the node model page from a node card", async () => {
		mockClient.listNodes.mockResolvedValue([{ id: "node-1", name: "本机", connected: true }]);
		mockClient.getNodeHealth.mockResolvedValue(null);
		const onOpenModels = vi.fn();

		render(<NodesView onOpenModels={onOpenModels} />);
		fireEvent.click(await screen.findByRole("button", { name: /模型/ }));

		expect(onOpenModels).toHaveBeenCalledWith("node-1");
	});

	it("opens the node command page from a node card", async () => {
		mockClient.listNodes.mockResolvedValue([{ id: "node-1", name: "本机", connected: true }]);
		mockClient.getNodeHealth.mockResolvedValue(null);
		const onOpenCommands = vi.fn();

		render(<NodesView onOpenCommands={onOpenCommands} />);
		fireEvent.click(await screen.findByRole("button", { name: /命令/ }));

		expect(onOpenCommands).toHaveBeenCalledWith("node-1");
	});

	it("claims a node with a 5-digit pairing code", async () => {
		mockClient.listNodes.mockResolvedValue([]);
		mockClient.claimPreview.mockResolvedValue({
			code: "12345",
			node_name: "office-mac",
			os: "darwin",
			arch: "arm64",
			agent_version: "0.1.0",
			expires_at: "2026-12-01T00:00:00Z",
		});
		mockClient.claimConfirm.mockResolvedValue({
			id: "node-1",
			name: "office-mac",
			connected: true,
		});

		render(<NodesView />);
		await screen.findByText("还没有节点");

		fireEvent.change(screen.getByLabelText("配对码"), { target: { value: "12345" } });
		fireEvent.click(screen.getByText("预览"));
		expect(await screen.findByText("office-mac")).toBeTruthy();

		fireEvent.click(screen.getByText("认领"));
		await waitFor(() => expect(mockClient.claimConfirm).toHaveBeenCalledWith("12345"));
		await waitFor(() => expect(mockClient.listNodes).toHaveBeenCalledTimes(2));
		expect((screen.getByLabelText("配对码") as HTMLInputElement).value).toBe("");
		expect(screen.queryByText("office-mac")).toBeNull();
	});

	it("drops the preview when the input changes", async () => {
		mockClient.listNodes.mockResolvedValue([]);
		mockClient.claimPreview.mockResolvedValue({
			code: "12345",
			node_name: "office-mac",
			os: "darwin",
			arch: "arm64",
			agent_version: "0.1.0",
			expires_at: "2026-12-01T00:00:00Z",
		});

		render(<NodesView />);
		await screen.findByText("还没有节点");

		fireEvent.change(screen.getByLabelText("配对码"), { target: { value: "12345" } });
		fireEvent.click(screen.getByText("预览"));
		await screen.findByText("office-mac");
		expect(screen.getByRole("button", { name: "认领" })).toBeTruthy();

		fireEvent.change(screen.getByLabelText("配对码"), { target: { value: "54321" } });

		expect(screen.queryByText("office-mac")).toBeNull();
		expect(screen.queryByRole("button", { name: "认领" })).toBeNull();
		expect(mockClient.claimConfirm).not.toHaveBeenCalled();
	});

	it("asks for a control-plane account when the claim needs login", async () => {
		mockClient.listNodes.mockResolvedValue([]);
		mockClient.claimPreview.mockRejectedValue(
			new ApiError(403, "user_required", "control-plane user required"),
		);

		render(<NodesView />);
		await screen.findByText("还没有节点");

		fireEvent.change(screen.getByLabelText("配对码"), { target: { value: "12345" } });
		fireEvent.click(screen.getByText("预览"));

		expect(await screen.findByText("需要控制面账号：请先登录控制面后再认领")).toBeTruthy();
		expect(screen.getByText("重新加载")).toBeTruthy();
	});

	it("renames a node from the node card", async () => {
		mockClient.listNodes.mockResolvedValue([
			{
				id: "node-1",
				name: "旧名字",
				connected: true,
				capabilities: [],
				os: "linux",
				arch: "x64",
				agent_version: "1",
				last_seen: "",
			},
		]);
		mockClient.renameNode.mockResolvedValue({
			id: "node-1",
			name: "新名字",
			connected: true,
			capabilities: [],
			os: "linux",
			arch: "x64",
			agent_version: "1",
			last_seen: "",
		});
		render(<NodesView />);
		fireEvent.click(await screen.findByLabelText("重命名 旧名字"));
		fireEvent.change(screen.getByLabelText("节点显示名"), { target: { value: "新名字" } });
		fireEvent.click(screen.getByLabelText("保存节点名"));
		await waitFor(() => expect(mockClient.renameNode).toHaveBeenCalledWith("node-1", "新名字"));
		expect(await screen.findByText("新名字")).toBeTruthy();
	});
});

describe("PendingView", () => {
	it("shows the empty state", async () => {
		render(<PendingView onOpenSession={vi.fn()} />);

		expect(await screen.findByText("没有待处理")).toBeTruthy();
	});

	it("opens the session that owns a pending item", async () => {
		mockClient.getOverview.mockResolvedValue([
			{
				node_id: "node-1",
				name: "本机",
				connected: true,
				sessions: [
					{
						session_id: "sess-1",
						title: "修复登录",
						state: "waiting_permission",
						pending_permissions: 1,
						last_activity: "2026-11-24T00:00:00Z",
					},
				],
			},
		]);
		const onOpenSession = vi.fn();

		render(<PendingView onOpenSession={onOpenSession} />);

		await waitFor(() => expect(screen.getByText("修复登录")).toBeTruthy());
		fireEvent.click(screen.getByText("处理"));

		expect(onOpenSession).toHaveBeenCalledWith("node-1", "sess-1");
	});

	it("总数同时包含会话待处理与全局表单", async () => {
		mockClient.getOverview.mockResolvedValue([
			{
				node_id: "node-1",
				name: "本机",
				connected: true,
				sessions: [
					{
						session_id: "sess-1",
						title: "修复登录",
						state: "waiting_permission",
						pending_permissions: 1,
						last_activity: "2026-11-24T00:00:00Z",
					},
				],
			},
		]);
		mockClient.listNodeForms.mockResolvedValue([
			{ id: "form-1", session_id: "sess-1", title: "全局表单", fields: [] },
		]);

		render(<PendingView onOpenSession={vi.fn()} />);

		expect(await screen.findByText("2 条待处理")).toBeTruthy();
	});
});
