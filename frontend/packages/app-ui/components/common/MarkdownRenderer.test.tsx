import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { CODE_BLOCK_THEME_STORAGE_KEY } from "./codeBlockTheme";
import { MarkdownRenderer } from "./MarkdownRenderer";

vi.mock("./PlanBlock", () => ({
	PlanBlock: ({ fileId, children }: { fileId: string; children: React.ReactNode }) => (
		<div data-testid="plan-block" data-file-id={fileId}>
			{children}
		</div>
	),
}));

describe("MarkdownRenderer plan directive", () => {
	it("renders a published plan directive as a plan block", () => {
		render(
			<MarkdownRenderer
				content={':::plan{"file_id":"file_plan_1","summary_lines":1,"total_lines":2}\nInspect\n:::'}
			/>,
		);

		expect(screen.getByTestId("plan-block")).toHaveAttribute("data-file-id", "file_plan_1");
		expect(screen.getByTestId("plan-block")).toHaveTextContent("Inspect");
	});
});

describe("MarkdownRenderer external links", () => {
	afterEach(() => {
		delete (window as Window & { leworkDesktop?: unknown }).leworkDesktop;
	});

	it("opens external links in a new browser context instead of navigating in place", () => {
		const openExternal = vi.fn().mockResolvedValue(true);
		(window as Window & { leworkDesktop?: { openExternal: typeof openExternal } }).leworkDesktop = {
			openExternal,
		};

		render(<MarkdownRenderer content="See [docs](https://example.com/docs) for details." />);

		const link = screen.getByRole("link", { name: "docs" });
		expect(link).toHaveAttribute("href", "https://example.com/docs");
		expect(link).toHaveAttribute("target", "_blank");
		expect(link).toHaveAttribute("rel", "noopener noreferrer");

		fireEvent.click(link);
		expect(openExternal).toHaveBeenCalledWith("https://example.com/docs");
	});
});

describe("MarkdownRenderer local preview", () => {
	afterEach(() => {
		cleanup();
		delete (window as Window & { leworkDesktop?: unknown }).leworkDesktop;
	});

	it("routes loopback links to the desktop preview callback", () => {
		const localPreview = vi.fn();

		render(
			<MarkdownRenderer
				content="Open [app](http://localhost:5173/dashboard)."
				localPreview={localPreview}
			/>,
		);

		fireEvent.click(screen.getByRole("link", { name: "app" }));
		expect(localPreview).toHaveBeenCalledWith("http://localhost:5173/dashboard");
	});

	it("keeps external links on the normal external path", () => {
		const localPreview = vi.fn();
		const openExternal = vi.fn().mockResolvedValue(true);
		(window as Window & { leworkDesktop?: { openExternal: typeof openExternal } }).leworkDesktop = {
			openExternal,
		};

		render(
			<MarkdownRenderer content="See [docs](https://example.com)." localPreview={localPreview} />,
		);

		fireEvent.click(screen.getByRole("link", { name: "docs" }));
		expect(openExternal).toHaveBeenCalledWith("https://example.com");
		expect(localPreview).not.toHaveBeenCalled();
	});

	it("leaves loopback links unchanged when no preview callback is provided", () => {
		const open = vi.spyOn(window, "open").mockImplementation(() => null);

		render(<MarkdownRenderer content="Open [app](http://localhost:5173)." />);

		const link = screen.getByRole("link", { name: "app" });
		expect(link).toHaveAttribute("target", "_blank");
		fireEvent.click(link);
		expect(open).toHaveBeenCalledWith("http://localhost:5173", "_blank", "noopener,noreferrer");
		open.mockRestore();
	});
});

describe("MarkdownRenderer code blocks", () => {
	afterEach(() => {
		cleanup();
		window.localStorage.removeItem(CODE_BLOCK_THEME_STORAGE_KEY);
	});
	it("renders fenced code with a theme switch control", () => {
		render(
			<MarkdownRenderer
				content={`\`\`\`ts
const answer = 42;
\`\`\``}
			/>,
		);

		expect(document.querySelector('[data-slot="code-block"]')).toHaveAttribute(
			"data-theme",
			"light",
		);
		expect(screen.getByRole("switch", { name: "切换为暗色代码块" })).toBeInTheDocument();
		expect(screen.getByText("const answer = 42;")).toBeInTheDocument();
	});

	it("copies code without the markdown fences", async () => {
		const writeText = vi.fn().mockResolvedValue(undefined);
		Object.defineProperty(navigator, "clipboard", {
			configurable: true,
			value: { writeText },
		});

		render(
			<MarkdownRenderer
				content={`\`\`\`ts
const answer = 42;
\`\`\``}
			/>,
		);

		fireEvent.click(screen.getByRole("button", { name: "复制代码" }));

		expect(writeText).toHaveBeenCalledWith("const answer = 42;\n");
		await waitFor(() => {
			expect(screen.getByRole("button", { name: "已复制代码" })).toBeInTheDocument();
		});
	});

	it("shares code theme across separate replies", () => {
		render(
			<>
				<MarkdownRenderer
					content={`\`\`\`ts
const first = 1;
\`\`\``}
				/>
				<MarkdownRenderer
					content={`\`\`\`ts
const second = 2;
\`\`\``}
				/>
			</>,
		);

		const toggles = screen.getAllByRole("switch", { name: "切换为暗色代码块" });
		fireEvent.click(toggles[0]!);

		const blocks = document.querySelectorAll('[data-slot="code-block"]');
		expect(blocks[0]).toHaveAttribute("data-theme", "dark");
		expect(blocks[1]).toHaveAttribute("data-theme", "dark");
	});
});

describe("MarkdownRenderer file links", () => {
	afterEach(cleanup);

	it("turns bare workspace paths into clickable files", () => {
		const onOpen = vi.fn();
		render(
			<MarkdownRenderer
				content="见 src/a.ts 与 docs/b.md。"
				fileLinks={{ directory: "/repo", onOpen }}
			/>,
		);

		fireEvent.click(screen.getByRole("link", { name: "src/a.ts" }));
		expect(onOpen).toHaveBeenCalledWith("src/a.ts");
		fireEvent.click(screen.getByRole("link", { name: "docs/b.md" }));
		expect(onOpen).toHaveBeenCalledWith("docs/b.md");
	});

	it("turns inline code paths into clickable files", () => {
		const onOpen = vi.fn();
		render(
			<MarkdownRenderer content="改 `src/a.ts` 即可" fileLinks={{ directory: "/repo", onOpen }} />,
		);

		fireEvent.click(screen.getByRole("link", { name: "src/a.ts" }));
		expect(onOpen).toHaveBeenCalledWith("src/a.ts");
	});

	it("leaves fenced code blocks alone", () => {
		const onOpen = vi.fn();
		const { container } = render(
			<MarkdownRenderer
				content={"```\nsrc/a.ts\n```"}
				fileLinks={{ directory: "/repo", onOpen }}
			/>,
		);

		expect(container.querySelector('[data-slot="code-block"]')).toBeInTheDocument();
		expect(screen.queryByRole("link", { name: "src/a.ts" })).toBeNull();
	});

	it("resolves relative markdown links inside the workspace", () => {
		const onOpen = vi.fn();
		render(
			<MarkdownRenderer content="[计划](docs/a.md)" fileLinks={{ directory: "/repo", onOpen }} />,
		);

		fireEvent.click(screen.getByRole("link", { name: "计划" }));
		expect(onOpen).toHaveBeenCalledWith("docs/a.md");
	});

	it("does not linkify paths outside the workspace or without fileLinks", () => {
		const onOpen = vi.fn();
		const { rerender } = render(
			<MarkdownRenderer
				content="看 /etc/passwd 与 src/a.ts"
				fileLinks={{ directory: "/repo", onOpen }}
			/>,
		);
		expect(screen.queryByRole("link", { name: "/etc/passwd" })).toBeNull();

		rerender(<MarkdownRenderer content="看 src/a.ts" />);
		expect(screen.queryByRole("link", { name: "src/a.ts" })).toBeNull();
	});
});

describe("MarkdownRenderer tables", () => {
	it("wraps GFM tables for horizontal scrolling", () => {
		const { container } = render(<MarkdownRenderer content={"| a | b |\n| - | - |\n| 1 | 2 |"} />);
		const wrap = container.querySelector(".markdown-table-wrap");
		expect(wrap).not.toBeNull();
		expect(wrap?.querySelector("table")).not.toBeNull();
	});

	it("keeps the table container and horizontal scroll position across rerenders", () => {
		const onOpen = vi.fn();
		const content = "| a | b |\n| - | - |\n| 1 | 2 |";
		const view = render(
			<MarkdownRenderer content={content} fileLinks={{ directory: "/repo", onOpen }} />,
		);
		const wrap = view.container.querySelector(".markdown-table-wrap") as HTMLDivElement;
		wrap.scrollLeft = 120;

		view.rerender(
			<MarkdownRenderer content={content} fileLinks={{ directory: "/repo", onOpen }} />,
		);

		expect(view.container.querySelector(".markdown-table-wrap")).toBe(wrap);
		expect(wrap.scrollLeft).toBe(120);
	});
});

describe("MarkdownRenderer diagrams", () => {
	it("keeps unfenced structure diagrams preformatted", () => {
		const { container } = render(
			<MarkdownRenderer content={"输入\n  │\n  ▼\n01  图片输入 ──► StandardImage"} />,
		);
		const pre = container.querySelector('[data-slot="code-block"] pre');
		expect(pre).not.toBeNull();
		expect(pre?.textContent).toContain("  │\n  ▼\n01  图片输入 ──► StandardImage");
	});
});
