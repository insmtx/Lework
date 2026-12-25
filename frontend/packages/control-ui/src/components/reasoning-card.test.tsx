// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import type { ContentPart } from "@lework/api";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Message } from "../types";
import { ReasoningCard } from "./reasoning-card";

function message(text: string): Message {
	return { id: "m1", role: "assistant", parts: [{ type: "reasoning", text }] };
}

function messageWithParts(parts: ContentPart[]): Message {
	return { id: "m1", role: "assistant", parts };
}

afterEach(() => {
	cleanup();
	vi.useRealTimers();
});

describe("ReasoningCard", () => {
	it("brief 模式先给摘要，点击后展开全文", () => {
		const long = "先想一步。".repeat(40);
		render(<ReasoningCard message={message(long)} mode="brief" />);

		expect(screen.getByText("思考过程")).toBeInTheDocument();
		expect(screen.queryByText(long)).toBeNull();
		expect(screen.getByText(/…$/)).toBeInTheDocument();

		fireEvent.click(screen.getByRole("button", { name: "展开或收起思考过程" }));
		expect(screen.getByText(long)).toBeInTheDocument();
	});

	it("full 模式默认展开", () => {
		const long = "先想一步。".repeat(40);
		render(<ReasoningCard message={message(long)} mode="full" />);
		expect(screen.getByText(long)).toBeInTheDocument();
	});

	it("没有思考内容时不渲染", () => {
		const { container } = render(
			<ReasoningCard message={{ id: "m1", role: "assistant" }} mode="brief" />,
		);
		expect(container).toBeEmptyDOMElement();
	});
});

describe("ReasoningCard timing", () => {
	it("完成后的思考头显显示 duration_ms 耗时", () => {
		render(
			<ReasoningCard
				message={messageWithParts([
					{
						type: "reasoning",
						text: "先看目录",
						timing: { kind: "reasoning", id: "r1", status: "completed", duration_ms: 1500 },
					},
				])}
				mode="brief"
			/>,
		);

		expect(screen.getByText("1.5s")).toBeInTheDocument();
	});

	it("运行中的思考用 LiveDuration 实时增长", () => {
		vi.useFakeTimers();
		vi.setSystemTime(10_000);
		render(
			<ReasoningCard
				message={messageWithParts([
					{
						type: "reasoning",
						text: "先看目录",
						timing: { kind: "reasoning", id: "r1", status: "running", started_at: 8_000 },
					},
				])}
				mode="brief"
			/>,
		);

		expect(screen.getByText("2.0s")).toBeInTheDocument();
		act(() => {
			vi.advanceTimersByTime(1_000);
		});
		expect(screen.getByText("3.0s")).toBeInTheDocument();
	});

	it("没有 timing 时不显示耗时", () => {
		render(<ReasoningCard message={message("先看目录")} mode="brief" />);

		const header = screen.getByRole("button", { name: "展开或收起思考过程" });
		expect(header.textContent).not.toMatch(/耗时|\d+(?:\.\d+)?(?:ms|s)/);
	});

	it("有 timing 但没有时长时显示耗时未知", () => {
		render(
			<ReasoningCard
				message={messageWithParts([
					{
						type: "reasoning",
						text: "先看目录",
						timing: { kind: "reasoning", id: "r1", status: "completed" },
					},
				])}
				mode="brief"
			/>,
		);

		expect(screen.getByText("耗时未知")).toBeInTheDocument();
	});

	it("多个 reasoning part 求和并标出未知", () => {
		render(
			<ReasoningCard
				message={messageWithParts([
					{
						type: "reasoning",
						text: "第一段",
						timing: { kind: "reasoning", duration_ms: 1000 },
					},
					{
						type: "reasoning",
						text: "第二段",
						timing: { kind: "reasoning", duration_ms: 500 },
					},
					{
						type: "reasoning",
						text: "第三段",
						timing: { kind: "reasoning" },
					},
				])}
				mode="brief"
			/>,
		);

		expect(screen.getByText("1.5s · 耗时未知")).toBeInTheDocument();
	});
});
