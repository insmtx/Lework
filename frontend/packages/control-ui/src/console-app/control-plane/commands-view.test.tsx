// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import type { ApiClient, NodeCommand, NodeView, ProjectSummary } from "@lework/api";
import { ApiError } from "@lework/api";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ControlApiProvider } from "../../context";
import { CommandsView } from "./commands-view";

const node: NodeView = {
	id: "n1",
	name: "本机",
	os: "linux",
	arch: "amd64",
	agent_version: "1.0.0",
	capabilities: [
		"command.list",
		"command.save",
		"command.delete",
		"engine.pi",
		"engine.codex",
		"engine.dsh",
	],
	connected: true,
	last_seen: "",
};

const otherNode: NodeView = {
	...node,
	id: "n2",
	name: "办公室",
	capabilities: ["command.list", "command.save", "command.delete"],
};

const projects: ProjectSummary[] = [
	{
		key: "proj-1",
		id: "p1",
		canonical: "/work/demo",
		nodes: [
			{
				node_id: "n1",
				online: true,
				last_seen: "2026-12-01T00:00:00Z",
				canonical: "/srv/demo",
			},
		],
		last_seen: "2026-12-01T00:00:00Z",
	},
	{
		key: "proj-2",
		id: "p2",
		canonical: "/work/other",
		nodes: [{ node_id: "n2", online: true, last_seen: "2026-12-01T00:00:00Z" }],
		last_seen: "2026-12-01T00:00:00Z",
	},
];

const commands: NodeCommand[] = [
	{
		name: "review",
		description: "审查代码",
		scope: "global",
		source: "custom",
		editable: true,
		prompt: "Review $ARGUMENTS",
	},
	{
		name: "help",
		description: "显示帮助",
		scope: "global",
		source: "builtin",
		editable: false,
	},
];

function fakeClient(overrides: Partial<ApiClient> = {}) {
	return {
		listNodes: vi.fn().mockResolvedValue([node, otherNode]),
		listProjects: vi.fn().mockResolvedValue(projects),
		listNodeCommands: vi.fn().mockResolvedValue({ commands }),
		saveNodeCommand: vi.fn().mockResolvedValue(commands[0]),
		deleteNodeCommand: vi.fn().mockResolvedValue({ name: "review", scope: "global" }),
		...overrides,
	} as unknown as ApiClient;
}

function renderView(client: ApiClient, nodeID?: string, onBack?: () => void) {
	return render(
		<ControlApiProvider client={client}>
			<CommandsView nodeID={nodeID} onBack={onBack} />
		</ControlApiProvider>,
	);
}

afterEach(cleanup);

describe("CommandsView", () => {
	it("loads the selected node commands and passes project canonical as directory", async () => {
		const client = fakeClient();
		renderView(client, "n1");

		await waitFor(() =>
			expect(client.listNodeCommands).toHaveBeenCalledWith("n1", {
				engine: "opencode",
				scope: "global",
				directory: undefined,
			}),
		);
		expect(await screen.findByText("/review")).toBeTruthy();
		expect(screen.getByText("内置只读")).toBeTruthy();

		fireEvent.change(screen.getByLabelText("引擎"), { target: { value: "pi" } });
		fireEvent.change(screen.getByLabelText("作用域"), { target: { value: "project" } });

		await waitFor(() =>
			expect(client.listNodeCommands).toHaveBeenCalledWith("n1", {
				engine: "pi",
				scope: "project",
				directory: "/srv/demo",
			}),
		);

		fireEvent.change(screen.getByLabelText("作用域"), { target: { value: "global" } });
		fireEvent.change(screen.getByLabelText("节点"), { target: { value: "n2" } });
		await waitFor(() =>
			expect(client.listNodeCommands).toHaveBeenCalledWith("n2", {
				engine: "opencode",
				scope: "global",
				directory: undefined,
			}),
		);
	});

	it("shows an unsupported notice for DSH without requesting", async () => {
		const client = fakeClient();
		renderView(client, "n1");
		await screen.findByText("/review");
		vi.mocked(client.listNodeCommands).mockClear();

		fireEvent.change(screen.getByLabelText("引擎"), { target: { value: "dsh" } });

		expect(await screen.findByText("该引擎不支持文件方式管理斜杠命令")).toBeTruthy();
		expect(client.listNodeCommands).not.toHaveBeenCalled();
	});

	it("shows a notice when the node agent lacks command capability", async () => {
		const client = fakeClient({
			listNodes: vi.fn().mockResolvedValue([{ ...node, capabilities: ["engine.dsh"] }]),
		});
		renderView(client, "n1");

		expect(await screen.findByText(/节点 agent 版本过旧/)).toBeTruthy();
		expect(client.listNodeCommands).not.toHaveBeenCalled();
	});

	it("shows the capability notice when the server rejects the request", async () => {
		const client = fakeClient({
			listNodeCommands: vi
				.fn()
				.mockRejectedValue(new ApiError(409, "capability_unavailable", "capability unavailable")),
		});
		renderView(client, "n1");

		expect(await screen.findByText(/节点 agent 版本过旧/)).toBeTruthy();
	});

	it("adds a command and refreshes the list", async () => {
		const client = fakeClient();
		renderView(client, "n1");
		await screen.findByText("/review");

		fireEvent.change(screen.getByLabelText("命令名称"), { target: { value: "fix-it" } });
		fireEvent.change(screen.getByLabelText("描述"), { target: { value: "修复问题" } });
		fireEvent.change(screen.getByLabelText("提示词正文"), { target: { value: "Fix $ARGUMENTS" } });
		fireEvent.click(screen.getByRole("button", { name: "新增命令" }));

		await waitFor(() =>
			expect(client.saveNodeCommand).toHaveBeenCalledWith("n1", {
				engine: "opencode",
				scope: "global",
				directory: undefined,
				name: "fix-it",
				description: "修复问题",
				prompt: "Fix $ARGUMENTS",
			}),
		);
		await waitFor(() => expect(client.listNodeCommands).toHaveBeenCalledTimes(2));
		expect((screen.getByLabelText("命令名称") as HTMLInputElement).value).toBe("");
	});

	it("edits an existing command with overwrite and resets the form", async () => {
		const client = fakeClient();
		renderView(client, "n1");
		await screen.findByText("/review");

		expect(screen.queryByRole("button", { name: "编辑 help" })).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "编辑 review" }));

		expect(screen.getByText("编辑 /review")).toBeTruthy();
		const nameInput = screen.getByLabelText("命令名称") as HTMLInputElement;
		expect(nameInput.value).toBe("review");
		expect(nameInput.disabled).toBe(true);
		expect((screen.getByLabelText("描述") as HTMLInputElement).value).toBe("审查代码");
		expect((screen.getByLabelText("提示词正文") as HTMLTextAreaElement).value).toBe(
			"Review $ARGUMENTS",
		);

		fireEvent.change(screen.getByLabelText("描述"), { target: { value: "审查改动" } });
		fireEvent.change(screen.getByLabelText("提示词正文"), { target: { value: "New body" } });
		fireEvent.click(screen.getByRole("button", { name: "保存修改" }));

		await waitFor(() =>
			expect(client.saveNodeCommand).toHaveBeenCalledWith("n1", {
				engine: "opencode",
				scope: "global",
				directory: undefined,
				name: "review",
				description: "审查改动",
				prompt: "New body",
				overwrite: true,
			}),
		);
		await waitFor(() => expect(client.listNodeCommands).toHaveBeenCalledTimes(2));
		expect(screen.getByRole("heading", { name: "新增命令" })).toBeTruthy();
		expect((screen.getByLabelText("命令名称") as HTMLInputElement).value).toBe("");
	});

	it("deletes only editable commands after inline confirmation", async () => {
		const client = fakeClient();
		renderView(client, "n1");
		await screen.findByText("/review");

		expect(screen.queryByRole("button", { name: "删除 help" })).toBeNull();
		fireEvent.click(screen.getByRole("button", { name: "删除 review" }));
		expect(client.deleteNodeCommand).not.toHaveBeenCalled();

		fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
		await waitFor(() =>
			expect(client.deleteNodeCommand).toHaveBeenCalledWith("n1", {
				engine: "opencode",
				scope: "global",
				directory: undefined,
				name: "review",
			}),
		);
		await waitFor(() => expect(client.listNodeCommands).toHaveBeenCalledTimes(2));
	});
});
