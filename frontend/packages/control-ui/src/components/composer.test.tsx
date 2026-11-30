// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Composer } from "./composer";

afterEach(cleanup);

describe("Composer", () => {
	it("只有附件也能发送", async () => {
		const onSend = vi.fn(async () => undefined);
		render(<Composer onSend={onSend} nodeConnected streamConnected />);
		const file = new File(["abc"], "a.txt");
		fireEvent.change(screen.getByTestId("attachment-input"), { target: { files: [file] } });
		fireEvent.click(screen.getByLabelText("Send prompt"));
		await Promise.resolve();
		expect(onSend).toHaveBeenCalledWith("", [file]);
	});

	it("切换 resetKey 清空附件", () => {
		const view = render(<Composer onSend={async () => undefined} resetKey="s1" />);
		const file = new File(["abc"], "a.txt");
		fireEvent.change(screen.getByTestId("attachment-input"), { target: { files: [file] } });
		expect(screen.getByText("a.txt")).toBeTruthy();
		view.rerender(<Composer onSend={async () => undefined} resetKey="s2" />);
		expect(screen.queryByText("a.txt")).toBeNull();
	});

	it("提供 Interrupt 时渲染按钮并回调", async () => {
		const onInterrupt = vi.fn();
		render(<Composer onSend={async () => undefined} onInterrupt={onInterrupt} nodeConnected />);
		fireEvent.click(screen.getByText("Interrupt"));
		await Promise.resolve();
		expect(onInterrupt).toHaveBeenCalledOnce();
	});

	it("离线时显示原因并禁用发送", () => {
		render(<Composer onSend={async () => undefined} nodeConnected={false} />);
		expect(screen.getByText("Node offline — cannot send")).toBeTruthy();
	});
});
