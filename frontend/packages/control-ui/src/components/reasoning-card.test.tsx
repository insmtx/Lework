// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { Message } from "../types";
import { ReasoningCard } from "./reasoning-card";

function message(text: string): Message {
	return { id: "m1", role: "assistant", parts: [{ type: "reasoning", text }] };
}

afterEach(cleanup);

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
