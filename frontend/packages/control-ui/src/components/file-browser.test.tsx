// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import type { ApiClient, FileReadResult } from "@lework/api";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ControlApiProvider } from "../context";
import { FileBrowser } from "./file-browser";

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

const file: FileReadResult = {
	path: "src/a.ts",
	encoding: "utf-8",
	content: "export const a = 1;",
	size: 19,
	truncated: false,
};

function fakeClient(
	readFile: (
		node: string,
		directory: string,
		path: string,
		maxBytes?: number,
	) => Promise<FileReadResult>,
) {
	return {
		listFiles: vi.fn((_node: string, _dir: string, path: string) =>
			Promise.resolve(
				path === "" ? [{ path: "src/", type: "directory" }] : [{ path: "a.ts", type: "file" }],
			),
		),
		readFile: vi.fn(readFile),
		fileDownloadUrl: vi.fn().mockReturnValue("/api/nodes/n1/files/download"),
	} as unknown as ApiClient;
}

function renderBrowser(client: ApiClient, initialPath: string, requestKey: number) {
	return render(
		<ControlApiProvider client={client}>
			<FileBrowser
				nodeID="n1"
				sourceHref="/workspaces/console"
				directory="/repo"
				initialPath={initialPath}
				requestKey={requestKey}
			/>
		</ControlApiProvider>,
	);
}

afterEach(cleanup);

describe("FileBrowser initialPath", () => {
	it("打开会话里的相对路径并懒加载展开定位", async () => {
		const client = fakeClient(vi.fn().mockResolvedValue(file));
		renderBrowser(client, "src/a.ts", 1);

		await waitFor(() => expect(client.readFile).toHaveBeenCalledWith("n1", "/repo", "src/a.ts"));
		expect(client.listFiles).toHaveBeenCalledWith("n1", "/repo", "src");
		expect(await screen.findByText("src")).toBeTruthy();
		expect(await screen.findByText("a.ts")).toBeTruthy();
		await waitFor(() => expect(document.body.textContent).toContain("export const a = 1;"));
	});

	it("requestKey 变化时重新打开同一路径", async () => {
		const client = fakeClient(vi.fn().mockResolvedValue(file));
		const { rerender } = renderBrowser(client, "src/a.ts", 1);
		await waitFor(() => expect(client.readFile).toHaveBeenCalledTimes(1));

		rerender(
			<ControlApiProvider client={client}>
				<FileBrowser
					nodeID="n1"
					sourceHref="/workspaces/console"
					directory="/repo"
					initialPath="src/a.ts"
					requestKey={2}
				/>
			</ControlApiProvider>,
		);

		await waitFor(() => expect(client.readFile).toHaveBeenCalledTimes(2));
	});

	it("只保留最后一次点击的文件", async () => {
		let resolveA: (value: FileReadResult) => void = () => undefined;
		const client = fakeClient((_node, _dir, path) =>
			path === "a.ts"
				? new Promise<FileReadResult>((resolve) => {
						resolveA = resolve;
					})
				: Promise.resolve({ ...file, path: "b.ts", content: "export const b = 2;" }),
		);
		vi.mocked(client.listFiles).mockResolvedValue([
			{ path: "a.ts", type: "file" },
			{ path: "b.ts", type: "file" },
		]);
		renderBrowser(client, "", 1);

		fireEvent.click(await screen.findByText("a.ts"));
		fireEvent.click(await screen.findByText("b.ts"));
		await waitFor(() => expect(document.body.textContent).toContain("export const b = 2;"));

		await act(async () => {
			resolveA(file);
		});
		expect(document.body.textContent).not.toContain("export const a = 1;");
	});

	it("媒体文件只探测大小，不做整份读取", async () => {
		const image: FileReadResult = {
			path: "a.png",
			encoding: "base64",
			content: "",
			size: 2048,
			truncated: true,
		};
		const client = fakeClient(vi.fn().mockResolvedValue(image));
		vi.mocked(client.listFiles).mockResolvedValue([{ path: "a.png", type: "file" }]);
		renderBrowser(client, "", 1);

		fireEvent.click(await screen.findByText("a.png"));
		await waitFor(() => expect(client.readFile).toHaveBeenCalledWith("n1", "/repo", "a.png", 1));
	});

	it("切换节点时清空旧预览", async () => {
		const client = fakeClient(vi.fn().mockResolvedValue(file));
		const { rerender } = renderBrowser(client, "src/a.ts", 1);
		await waitFor(() => expect(document.body.textContent).toContain("export const a = 1;"));

		rerender(
			<ControlApiProvider client={client}>
				<FileBrowser
					nodeID="n2"
					sourceHref="/workspaces/console"
					directory="/repo"
					requestKey={1}
				/>
			</ControlApiProvider>,
		);

		await waitFor(() => expect(document.body.textContent).not.toContain("export const a = 1;"));
	});
});
