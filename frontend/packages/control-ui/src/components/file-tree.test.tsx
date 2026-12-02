// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import type { ApiClient, FileInfo } from "@lework/api";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ControlApiProvider } from "../context";
import { FileTree } from "./file-tree";

function fakeClient(tree: Record<string, FileInfo[]>) {
	return {
		listFiles: vi.fn((_node: string, _dir: string, path: string) =>
			Promise.resolve(tree[path] ?? []),
		),
	} as unknown as ApiClient;
}

function renderTree(client: ApiClient, props: { revealPath?: string; selectedPath?: string } = {}) {
	return render(
		<ControlApiProvider client={client}>
			<FileTree nodeID="n1" directory="/repo" onSelectFile={vi.fn()} {...props} />
		</ControlApiProvider>,
	);
}

afterEach(cleanup);

describe("FileTree", () => {
	it("展开目录时只请求一次", async () => {
		const client = fakeClient({
			"": [{ path: "src/", type: "directory" }],
			src: [{ path: "a.ts", type: "file" }],
		});
		renderTree(client);

		fireEvent.click(await screen.findByText("src"));
		expect(await screen.findByText("a.ts")).toBeTruthy();
		expect(client.listFiles).toHaveBeenCalledWith("n1", "/repo", "src");

		fireEvent.click(screen.getByText("src"));
		fireEvent.click(screen.getByText("src"));
		await waitFor(() => expect(client.listFiles).toHaveBeenCalledTimes(2));
	});

	it("revealPath 逐级展开上级目录并高亮文件", async () => {
		const client = fakeClient({
			"": [{ path: "src/", type: "directory" }],
			src: [{ path: "deep/", type: "directory" }],
			"src/deep": [{ path: "a.ts", type: "file" }],
		});
		renderTree(client, { revealPath: "src/deep/a.ts", selectedPath: "src/deep/a.ts" });

		expect(await screen.findByText("a.ts")).toBeTruthy();
		expect(client.listFiles).toHaveBeenCalledWith("n1", "/repo", "src");
		expect(client.listFiles).toHaveBeenCalledWith("n1", "/repo", "src/deep");
		expect(screen.getByText("a.ts").closest("button")?.className).toContain(
			"text-[var(--lework-primary)]",
		);
	});

	it("不请求越过工作区的路径", async () => {
		const client = fakeClient({ "": [{ path: "../evil/", type: "directory" }] });
		renderTree(client);

		fireEvent.click(await screen.findByText("../evil"));

		expect(await screen.findByText("文件路径超出了工作区范围。")).toBeTruthy();
		await waitFor(() => expect(client.listFiles).toHaveBeenCalledTimes(1));
		expect(client.listFiles).not.toHaveBeenCalledWith("n1", "/repo", "../evil");
	});

	it("不展开嵌套目录里的绝对路径条目", async () => {
		const client = fakeClient({
			"": [{ path: "src/", type: "directory" }],
			src: [{ path: "/etc/", type: "directory" }],
		});
		renderTree(client);

		fireEvent.click(await screen.findByText("src"));
		fireEvent.click(await screen.findByText("/etc"));

		expect(await screen.findByText("文件路径超出了工作区范围。")).toBeTruthy();
		expect(client.listFiles).not.toHaveBeenCalledWith("n1", "/repo", "src//etc");
	});

	it("绝对路径 revealPath 按工作区目录归一化后展开", async () => {
		const client = fakeClient({
			"": [{ path: "src/", type: "directory" }],
			src: [{ path: "a.ts", type: "file" }],
		});
		renderTree(client, { revealPath: "/repo/src/a.ts", selectedPath: "src/a.ts" });

		expect(await screen.findByText("a.ts")).toBeTruthy();
		expect(client.listFiles).toHaveBeenCalledWith("n1", "/repo", "src");
	});
});
