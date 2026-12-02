// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import type { ContentPart } from "@lework/api";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ToolCard } from "./tool-card";

function part(status: string): ContentPart {
	return { type: "tool", tool: "bash", callID: "c1", state: { status, input: { command: "pnpm test" } } };
}

afterEach(cleanup);

describe("ToolCard running state", () => {
	it("运行中显示加载指示并默认展开", () => {
		render(<ToolCard part={part("running")} />);

		expect(screen.getByLabelText("运行中")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "展开或收起工具调用详情" })).toHaveAttribute(
			"aria-expanded",
			"true",
		);
	});

	it("完成后自动折叠", () => {
		const { rerender } = render(<ToolCard part={part("running")} />);
		rerender(<ToolCard part={part("completed")} />);

		expect(screen.queryByLabelText("运行中")).toBeNull();
		expect(screen.getByRole("button", { name: "展开或收起工具调用详情" })).toHaveAttribute(
			"aria-expanded",
			"false",
		);
	});

	it("用户手动展开过的卡片完成时保持展开", () => {
		const { rerender } = render(<ToolCard part={part("running")} />);
		const header = screen.getByRole("button", { name: "展开或收起工具调用详情" });
		fireEvent.click(header);
		fireEvent.click(header);
		expect(header).toHaveAttribute("aria-expanded", "true");

		rerender(<ToolCard part={part("completed")} />);

		expect(screen.getByRole("button", { name: "展开或收起工具调用详情" })).toHaveAttribute(
			"aria-expanded",
			"true",
		);
	});
});
