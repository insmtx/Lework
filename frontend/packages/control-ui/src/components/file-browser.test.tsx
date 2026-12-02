// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import type { ApiClient, FileReadResult } from "@lework/api";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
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

function fakeClient(readFile: (node: string, directory: string, path: string) => Promise<FileReadResult>) {
	return {
		listFiles: vi.fn().mockResolvedValue([]),
		readFile: vi.fn(readFile),
		fileDownloadUrl: vi.fn().mockReturnValue("/api/nodes/n1/files/download"),
	} as unknown as ApiClient;
}

function renderBrowser(client: ApiClient, initialPath: string, requestKey: number) {
	return render(
		<ControlApiProvider client={client}>
			<FileBrowser nodeID="n1" directory="/repo" initialPath={initialPath} requestKey={requestKey} />
		</ControlApiProvider>,
	);
}

afterEach(cleanup);

describe("FileBrowser initialPath", () => {
	it("打开会话里的相对路径并按父目录定位列表", async () => {
		const client = fakeClient(vi.fn().mockResolvedValue(file));
		renderBrowser(client, "src/a.ts", 1);

		await waitFor(() => expect(client.readFile).toHaveBeenCalledWith("n1", "/repo", "src/a.ts"));
		expect(client.listFiles).toHaveBeenCalledWith("n1", "/repo", "src");
		expect(await screen.findByText("export const a = 1;")).toBeInTheDocument();
	});

	it("requestKey 变化时重新打开同一路径", async () => {
		const client = fakeClient(vi.fn().mockResolvedValue(file));
		const { rerender } = renderBrowser(client, "src/a.ts", 1);
		await waitFor(() => expect(client.readFile).toHaveBeenCalledTimes(1));

		rerender(
			<ControlApiProvider client={client}>
				<FileBrowser nodeID="n1" directory="/repo" initialPath="src/a.ts" requestKey={2} />
			</ControlApiProvider>,
		);

		await waitFor(() => expect(client.readFile).toHaveBeenCalledTimes(2));
	});
});
