// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { FilePreview } from "./file-preview";

afterEach(cleanup);

describe("FilePreview", () => {
	it("renders utf-8 text with syntax highlighting", () => {
		const { container } = render(
			<FilePreview
				file={{
					path: "a.ts",
					encoding: "utf-8",
					content: "export const a = 1;",
					size: 19,
					truncated: false,
				}}
			/>,
		);
		expect(container.textContent).toContain("export const a = 1;");
		expect(container.querySelector(".lework-syntax-keyword")?.textContent).toBe("export");
	});

	it("copies the whole text content", async () => {
		const writeText = vi.fn().mockResolvedValue(undefined);
		Object.defineProperty(navigator, "clipboard", {
			configurable: true,
			value: { writeText },
		});

		render(
			<FilePreview
				file={{
					path: "a.ts",
					encoding: "utf-8",
					content: "export const a = 1;",
					size: 19,
					truncated: false,
				}}
			/>,
		);

		fireEvent.click(screen.getByRole("button", { name: "复制文件内容" }));

		expect(writeText).toHaveBeenCalledWith("export const a = 1;");
		expect(await screen.findByRole("button", { name: "已复制文件内容" })).toBeTruthy();
	});

	it("offers a download for complete binary content", () => {
		render(
			<FilePreview
				file={{ path: "a.bin", encoding: "base64", content: "AAEC", size: 3, truncated: false }}
			/>,
		);
		expect(screen.getByText("二进制文件（3 B）")).toBeTruthy();
		expect(screen.getByText("下载")).toBeTruthy();
	});

	it("warns instead of offering a data-uri download for truncated content", () => {
		render(
			<FilePreview
				file={{
					path: "big.bin",
					encoding: "base64",
					content: "AAEC",
					size: 900000,
					truncated: true,
				}}
			/>,
		);
		expect(screen.queryByText("下载")).toBeNull();
		expect(screen.getByText("仅显示文件前 50 MB。")).toBeTruthy();
	});

	it("refuses files above the shared 50 MB preview limit", () => {
		render(
			<FilePreview
				file={{
					path: "big.png",
					encoding: "base64",
					content: "",
					size: 60 * 1024 * 1024,
					truncated: true,
				}}
				downloadUrl="/api/nodes/n1/files/download?directory=%2Frepo&path=big.png"
			/>,
		);
		expect(screen.getByText("文件超过 50 MB，无法预览，请下载后查看。")).toBeTruthy();
		expect(screen.queryByRole("img")).toBeNull();
	});

	it("renders markdown files as markdown", () => {
		render(
			<FilePreview
				file={{
					path: "docs/a.md",
					encoding: "utf-8",
					content: "# 标题\n\n正文",
					size: 20,
					truncated: false,
				}}
			/>,
		);
		expect(screen.getByRole("heading", { name: "标题" })).toBeTruthy();
		expect(screen.queryByText("# 标题")).toBeNull();
	});

	it("renders images from base64 content", () => {
		render(
			<FilePreview
				file={{ path: "a.png", encoding: "base64", content: "AAEC", size: 3, truncated: false }}
			/>,
		);
		const image = screen.getByRole("img");
		expect(image.getAttribute("src")).toBe("data:image/png;base64,AAEC");
	});

	it("renders large images through the download url without the truncation warning", () => {
		render(
			<FilePreview
				file={{
					path: "a.png",
					encoding: "base64",
					content: "AAEC",
					size: 900000,
					truncated: true,
				}}
				downloadUrl="/api/nodes/n1/files/download?directory=%2Frepo&path=a.png"
			/>,
		);
		const image = screen.getByRole("img");
		expect(image.getAttribute("src")).toBe(
			"/api/nodes/n1/files/download?directory=%2Frepo&path=a.png",
		);
		expect(screen.queryByText("仅显示文件前 50 MB。")).toBeNull();
	});

	it("renders pdfs inline through the download url", () => {
		render(
			<FilePreview
				file={{
					path: "manual.pdf",
					encoding: "base64",
					content: "JVBERi0=",
					size: 5,
					truncated: false,
				}}
				downloadUrl="/api/nodes/n1/files/download?directory=%2Frepo&path=manual.pdf"
			/>,
		);
		const frame = screen.getByTitle("manual.pdf");
		expect(frame.tagName).toBe("IFRAME");
		expect(frame.getAttribute("src")).toBe(
			"/api/nodes/n1/files/download?directory=%2Frepo&path=manual.pdf",
		);
	});

	it("offers a full download even when the preview is truncated", () => {
		render(
			<FilePreview
				file={{
					path: "big.md",
					encoding: "utf-8",
					content: "# 截断",
					size: 900000,
					truncated: true,
				}}
				downloadUrl="/api/nodes/n1/files/download?directory=%2Frepo&path=big.md"
			/>,
		);
		expect(screen.getByRole("link", { name: /下载/ }).getAttribute("href")).toBe(
			"/api/nodes/n1/files/download?directory=%2Frepo&path=big.md",
		);
	});
});
