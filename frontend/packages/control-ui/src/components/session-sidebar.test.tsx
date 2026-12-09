// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ControlApiProvider } from "../context";
import type { NodeView, ProjectSummary, Session } from "../types";
import { SessionSidebar } from "./session-sidebar";

afterEach(cleanup);

const nodes: NodeView[] = [
	{
		id: "n1",
		name: "本机",
		os: "linux",
		arch: "x64",
		agent_version: "1",
		capabilities: [],
		connected: true,
		last_seen: "",
	},
	{
		id: "n2",
		name: "远端",
		os: "linux",
		arch: "x64",
		agent_version: "1",
		capabilities: [],
		connected: true,
		last_seen: "",
	},
];
const project: ProjectSummary = {
	key: "p1",
	id: "p1",
	canonical: "/work/demo",
	nodes: [
		{ node_id: "n1", online: true, last_seen: "" },
		{ node_id: "n2", online: true, last_seen: "" },
	],
	last_seen: "",
};
const sessions = [
	{
		nodeID: "n1",
		session: {
			id: "s1",
			title: "修复登录",
			projectID: "p1",
			directory: "/work/demo",
			updatedAt: "2026-11-30T12:00:00Z",
		} as Session,
	},
	{
		nodeID: "n2",
		session: {
			id: "s1",
			title: "另一台同名会话",
			projectID: "p1",
			directory: "/work/demo",
			updatedAt: "2026-11-30T11:00:00Z",
		} as Session,
	},
	{
		nodeID: "n1",
		session: {
			id: "loose",
			title: "临时会话",
			directory: "/tmp/x",
			updatedAt: "2026-11-30T10:00:00Z",
		} as Session,
	},
];

function sidebar(overrides: Partial<React.ComponentProps<typeof SessionSidebar>> = {}) {
	return (
		<SessionSidebar
			projects={[project]}
			sessions={sessions}
			nodes={nodes}
			selectedNodeID="n1"
			selectedSessionID="s1"
			onSelectSession={vi.fn()}
			onNewTask={vi.fn()}
			onOpenProject={vi.fn()}
			loading={false}
			error={null}
			stateOf={() => "idle"}
			pendingOf={() => 0}
			onRefresh={vi.fn()}
			{...overrides}
		/>
	);
}

describe("SessionSidebar", () => {
	it("按项目分组并显示未分组会话", () => {
		render(sidebar());
		expect(screen.getByText("demo")).toBeTruthy();
		expect(screen.getByText("未分组")).toBeTruthy();
		expect(screen.getByText("临时会话")).toBeTruthy();
		expect(screen.queryByText(/还没有会话/)).toBeNull();
	});

	it("点击会话带上节点，避免同名会话串台", () => {
		const onSelectSession = vi.fn();
		render(sidebar({ onSelectSession }));
		fireEvent.click(screen.getByText("另一台同名会话"));
		expect(onSelectSession).toHaveBeenCalledWith("n2", "s1");
	});

	it("非嵌入侧栏保留新任务，项目名整条可点开项目", () => {
		const onNewTask = vi.fn();
		const onOpenProject = vi.fn();
		render(sidebar({ onNewTask, onOpenProject }));
		fireEvent.click(screen.getByText("＋ 新任务"));
		// 整条项目分组带都是按钮，点名字或计数都应和「查看全部」一样打开项目。
		fireEvent.click(screen.getByRole("button", { name: /demo/ }));
		expect(onNewTask).toHaveBeenCalledOnce();
		expect(onOpenProject).toHaveBeenCalledWith("p1");
	});

	it("会话超出预览条数时，查看全部仍进项目页", () => {
		const onOpenProject = vi.fn();
		const many = Array.from({ length: 7 }, (_, index) => ({
			nodeID: "n1",
			session: {
				id: `many-${index}`,
				title: `批量会话 ${index}`,
				projectID: "p1",
				directory: "/work/demo",
				updatedAt: `2026-11-2${index}T10:00:00Z`,
			} as Session,
		}));
		render(sidebar({ sessions: many, onOpenProject }));
		fireEvent.click(screen.getByText("查看全部"));
		expect(onOpenProject).toHaveBeenCalledWith("p1");
	});

	it("归档入口在行尾，点它不会打开会话", () => {
		const onToggleArchived = vi.fn();
		const onSelectSession = vi.fn();
		render(
			sidebar({
				archivedOf: (nodeID, sessionID) => nodeID === "n1" && sessionID === "s1",
				onToggleArchived,
				onSelectSession,
			}),
		);
		const title = screen.getByText("修复登录");
		expect(title.className).toContain("line-through");

		const archive = screen.getByLabelText("取消归档");
		const openButton = title.closest("button");
		expect(openButton).not.toBeNull();
		expect(openButton?.compareDocumentPosition(archive) ?? 0).toBe(
			Node.DOCUMENT_POSITION_FOLLOWING,
		);

		fireEvent.click(archive);
		expect(onToggleArchived).toHaveBeenCalledWith("n1", "s1");
		expect(onSelectSession).not.toHaveBeenCalled();
	});

	it("排序用 archivedOf，行标记用 markedArchivedOf", () => {
		const onToggleArchived = vi.fn();
		render(
			sidebar({
				archivedOf: () => false,
				markedArchivedOf: (nodeID, sessionID) => nodeID === "n1" && sessionID === "s1",
				onToggleArchived,
			}),
		);
		const title = screen.getByText("修复登录");
		expect(title.className).toContain("line-through");
		const other = screen.getByText("另一台同名会话");
		expect(title.compareDocumentPosition(other) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
		fireEvent.click(screen.getByLabelText("取消归档"));
		expect(onToggleArchived).toHaveBeenCalledWith("n1", "s1");
	});

	it("按 unreadOf 在行内显示未读圆点", () => {
		render(
			sidebar({
				unreadOf: (nodeID, sessionID) => nodeID === "n1" && sessionID === "s1",
			}),
		);
		expect(screen.getByLabelText("未读")).toBeTruthy();
	});

	it("没有会话时显示空状态", () => {
		render(sidebar({ sessions: [] }));
		expect(screen.getByText(/还没有会话/)).toBeTruthy();
	});

	it("embedded 模式交给外层侧栏决定宽度与底色", () => {
		const { container } = render(sidebar({ embedded: true }));
		const root = container.querySelector("aside");
		expect(root?.className ?? "").not.toContain("md:w-80");
		expect(root?.className ?? "").not.toContain("bg-[var(--lework-sidebar-bg)]/50");
	});

	it("行尾铅笔打开重命名弹窗并刷新列表", async () => {
		const renameSession = vi.fn().mockResolvedValue(undefined);
		const onRefresh = vi.fn();
		render(
			<ControlApiProvider client={{ renameSession } as never}>
				{sidebar({ onRefresh })}
			</ControlApiProvider>,
		);
		fireEvent.click(screen.getByLabelText("重命名会话 修复登录"));
		fireEvent.change(screen.getByLabelText("会话标题"), { target: { value: "新标题" } });
		fireEvent.click(screen.getByText("保存"));
		await waitFor(() => expect(renameSession).toHaveBeenCalledWith("n1", "s1", "新标题"));
		expect(onRefresh).toHaveBeenCalled();
	});
});
