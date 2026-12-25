// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import type { ContentPart } from "@lework/api";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ToolCard } from "./tool-card";

function part(
	status: string,
	timing?: ContentPart["timing"],
	tool = "bash",
	extraState: Record<string, unknown> = {},
): ContentPart {
	return {
		type: "tool",
		tool,
		callID: "c1",
		state: { status, input: { command: "pnpm test" }, ...extraState },
		...(timing ? { timing } : {}),
	};
}

afterEach(() => {
	cleanup();
	vi.useRealTimers();
});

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

describe("ToolCard timing", () => {
	it("运行中带 timing.started_at 显示实时耗时", () => {
		vi.useFakeTimers();
		vi.setSystemTime(10_000);
		render(
			<ToolCard
				part={part("running", {
					kind: "tool",
					id: "c1",
					status: "running",
					started_at: 8_000,
				})}
			/>,
		);

		expect(screen.getByText("2.0s")).toBeInTheDocument();
		act(() => {
			vi.advanceTimersByTime(1_000);
		});
		expect(screen.getByText("3.0s")).toBeInTheDocument();
	});

	it("完成后显示 duration_ms 耗时", () => {
		render(
			<ToolCard
				part={part("completed", {
					kind: "tool",
					id: "c1",
					status: "completed",
					duration_ms: 1500,
				})}
			/>,
		);

		expect(screen.getByText("1.5s")).toBeInTheDocument();
	});

	it("失败时同样显示耗时", () => {
		render(
			<ToolCard
				part={part("error", {
					kind: "tool",
					id: "c1",
					status: "failed",
					duration_ms: 2500,
				})}
			/>,
		);

		expect(screen.getByText("2.5s")).toBeInTheDocument();
	});

	it("只有 duration 没有 started_at 时显示静态时长，不进入实时增长", () => {
		vi.useFakeTimers();
		vi.setSystemTime(10_000);
		render(
			<ToolCard
				part={part("running", {
					kind: "tool",
					id: "c1",
					status: "completed",
					duration_ms: 1200,
				})}
			/>,
		);

		expect(screen.getByText("1.2s")).toBeInTheDocument();
		act(() => {
			vi.advanceTimersByTime(5_000);
		});
		expect(screen.getByText("1.2s")).toBeInTheDocument();
	});

	it("有 timing 但没有起止时间和时长时显示耗时未知", () => {
		render(<ToolCard part={part("completed", { kind: "tool", id: "c1", status: "completed" })} />);

		expect(screen.getByText("耗时未知")).toBeInTheDocument();
	});

	it("旧 agent 没有 timing 时头部不显示耗时", () => {
		render(
			<ToolCard
				part={part("completed", undefined, "bash", {
					time: { start: 1_000, end: 2_500 },
				})}
			/>,
		);

		const header = screen.getByRole("button", { name: "展开或收起工具调用详情" });
		expect(header.textContent).not.toMatch(/耗时|\d+(?:\.\d+)?(?:ms|s)/);
		expect(screen.queryByText(/0ms/)).toBeNull();
	});

	it.each(["bash", "shell"])("%s 展开区不重复显示耗时", (tool) => {
		render(
			<ToolCard
				part={part(
					"completed",
					{ kind: "tool", id: "c1", status: "completed", duration_ms: 1500 },
					tool,
				)}
			/>,
		);
		const header = screen.getByRole("button", { name: "展开或收起工具调用详情" });
		expect(within(header).getByText("1.5s")).toBeInTheDocument();

		fireEvent.click(header);
		expect(header).toHaveAttribute("aria-expanded", "true");
		expect(screen.getAllByText("1.5s")).toHaveLength(1);
	});
});
