// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ProjectFilesView } from "./project-files-view";

const { mockClient } = vi.hoisted(() => ({
	mockClient: {
		listProjects: vi.fn(),
		listNodes: vi.fn(),
		readFile: vi.fn(),
		fileDownloadUrl: vi.fn(() => "/download"),
	},
}));

vi.mock("../../context", () => ({ useControlApi: () => ({ client: mockClient }) }));

// 文件树与预览各有测试；这里只验证宿主注入的返回地址被透传。
vi.mock("../../components/file-tree", () => ({
	FileTree: ({ onSelectFile }: { onSelectFile: (path: string) => void }) => (
		<button type="button" onClick={() => onSelectFile("a.md")}>
			a.md
		</button>
	),
}));

vi.mock("../../components/file-preview", () => ({
	FilePreview: ({ sourceHref }: { sourceHref?: string }) => (
		<div data-testid="preview" data-href={sourceHref} />
	),
	isStreamedMedia: () => false,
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

beforeEach(() => {
	mockClient.listProjects.mockResolvedValue([
		{
			key: "p1",
			id: "p1",
			canonical: "/repo",
			primary_node_id: "n1",
			nodes: [{ node_id: "n1", online: true, last_seen: "", canonical: "/repo" }],
			last_seen: "",
		},
	]);
	mockClient.listNodes.mockResolvedValue([{ id: "n1", name: "本机", connected: true }]);
	mockClient.readFile.mockResolvedValue({
		path: "a.md",
		encoding: "utf-8",
		content: "# 标题",
		size: 6,
		truncated: false,
	});
});

afterEach(() => {
	cleanup();
	vi.clearAllMocks();
});

describe("ProjectFilesView 朗读返回地址", () => {
	it("把宿主注入的 sourceHref 传给文件预览", async () => {
		render(
			<ProjectFilesView
				projectKey="p1"
				sourceHref="/workspaces?project=p1&files=1"
				onBack={() => undefined}
			/>,
		);

		fireEvent.click(await screen.findByRole("button", { name: "a.md" }));
		// 全量并行跑测试时机器较忙，用例超时需大于下面的等待时间。
		const preview = await screen.findByTestId("preview", {}, { timeout: 10000 });
		expect(preview).toHaveAttribute("data-href", "/workspaces?project=p1&files=1");
	}, 15000);
});
