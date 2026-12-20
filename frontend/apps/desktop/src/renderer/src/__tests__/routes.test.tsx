// @vitest-environment jsdom

import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// 只验证路由表：共享页面替换成标记，避免在桌面测试里拉登录态和网络。
vi.mock("@lework/control-ui", async (importOriginal) => {
	const actual = await importOriginal<typeof import("@lework/control-ui")>();
	const marker = (name: string) => () => <div>{name}</div>;

	return {
		...actual,
		ConsoleShell: ({ children }: { children: ReactNode }) => <div>{children}</div>,
		ControlConsole: ({
			initialNodeID,
			initialSessionID,
		}: {
			initialNodeID?: string | null;
			initialSessionID?: string | null;
		}) =>
			initialNodeID || initialSessionID ? (
				<div>{`console:${initialNodeID ?? "none"}:${initialSessionID ?? "none"}`}</div>
			) : (
				<div>chat</div>
			),
		WorkspacesView: marker("workspaces"),
		NewTaskView: marker("new-task"),
		ProjectView: ({ projectKey }: { projectKey: string }) => <div>{`project:${projectKey}`}</div>,
		ProjectFilesView: ({ projectKey }: { projectKey: string }) => (
			<div>{`workspace-files:${projectKey}`}</div>
		),
		NodesView: marker("nodes"),
		CommandsView: ({ nodeID }: { nodeID: string }) => <div>{`commands:${nodeID}`}</div>,
		ModelsView: ({ nodeID }: { nodeID: string }) => <div>{`models:${nodeID}`}</div>,
		PendingView: marker("pending"),
		ControlSettingsView: marker("settings"),
	};
});

import { AppRoutes } from "../routes";

describe("desktop routes", () => {
	let container: HTMLDivElement;
	let root: Root;

	beforeEach(() => {
		container = document.createElement("div");
		document.body.appendChild(container);
		root = createRoot(container);
	});

	afterEach(() => {
		act(() => root.unmount());
		container.remove();
	});

	async function renderAt(path: string): Promise<string> {
		await act(async () => {
			root.render(
				<MemoryRouter key={path} initialEntries={[path]}>
					<AppRoutes />
				</MemoryRouter>,
			);
		});
		return container.textContent ?? "";
	}

	it("renders the five-entry routes", async () => {
		expect(await renderAt("/chat")).toContain("new-task");
		expect(await renderAt("/workspaces")).toContain("workspaces");
		expect(await renderAt("/workspaces/p1")).toContain("project:p1");
		expect(await renderAt("/workspaces/p1/files")).toContain("workspace-files:p1");
		expect(await renderAt("/workspaces/console?node=n&session=s")).toContain("console:n:s");
		expect(await renderAt("/nodes")).toContain("nodes");
		expect(await renderAt("/nodes/commands?node=n1")).toContain("commands:n1");
		expect(await renderAt("/nodes/models?node=n1")).toContain("models:n1");
		expect(await renderAt("/pending")).toContain("pending");
		expect(await renderAt("/settings")).toContain("settings");
	});

	it("redirects legacy paths to the new information architecture", async () => {
		expect(await renderAt("/projects/p1")).toContain("workspaces");
		expect(await renderAt("/models")).toContain("nodes");
		expect(await renderAt("/workbench")).toContain("new-task");
		expect(await renderAt("/unknown")).toContain("new-task");
	});
});
