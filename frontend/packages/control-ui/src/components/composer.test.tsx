// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Composer } from "./composer";

afterEach(() => {
	cleanup();
	window.localStorage.clear();
});

describe("Composer", () => {
	it("进入页面即聚焦输入框", () => {
		render(<Composer onSend={async () => undefined} />);
		expect(screen.getByRole("textbox")).toHaveFocus();
	});

	it("只有附件也能发送", async () => {
		const onSend = vi.fn(async () => undefined);
		render(<Composer onSend={onSend} nodeConnected streamConnected />);
		const file = new File(["abc"], "a.txt");
		fireEvent.change(screen.getByTestId("attachment-input"), { target: { files: [file] } });
		fireEvent.click(screen.getByLabelText("发送"));
		await Promise.resolve();
		expect(onSend).toHaveBeenCalledWith("", [file]);
	});

	it("切换 resetKey 清空附件并切换草稿", () => {
		const view = render(<Composer onSend={async () => undefined} resetKey="s1" />);
		const file = new File(["abc"], "a.txt");
		fireEvent.change(screen.getByTestId("attachment-input"), { target: { files: [file] } });
		fireEvent.change(screen.getByRole("textbox"), { target: { value: "会话一的草稿" } });
		expect(screen.getByText("a.txt")).toBeTruthy();
		view.rerender(<Composer onSend={async () => undefined} resetKey="s2" />);
		expect(screen.queryByText("a.txt")).toBeNull();
		expect(screen.getByRole("textbox")).toHaveValue("");

		fireEvent.change(screen.getByRole("textbox"), { target: { value: "会话二的草稿" } });
		view.rerender(<Composer onSend={async () => undefined} resetKey="s1" />);
		expect(screen.getByRole("textbox")).toHaveValue("会话一的草稿");
	});

	it("发送成功后清空该会话草稿", async () => {
		const onSend = vi.fn(async () => undefined);
		render(<Composer onSend={onSend} resetKey="s1" />);
		fireEvent.change(screen.getByRole("textbox"), { target: { value: "要发的内容" } });
		fireEvent.click(screen.getByLabelText("发送"));

		expect(onSend).toHaveBeenCalledWith("要发的内容", []);
		await waitFor(() => expect(screen.getByRole("textbox")).toHaveValue(""));
		expect(window.localStorage.getItem("lework-draft:s1")).toBeNull();
	});

	it("提供 Interrupt 时渲染按钮并回调", async () => {
		const onInterrupt = vi.fn();
		render(<Composer onSend={async () => undefined} onInterrupt={onInterrupt} nodeConnected />);
		fireEvent.click(screen.getByText("中断"));
		await Promise.resolve();
		expect(onInterrupt).toHaveBeenCalledOnce();
	});

	it("离线时显示原因并禁用发送", () => {
		render(<Composer onSend={async () => undefined} nodeConnected={false} />);
		expect(screen.getByText("节点离线，无法发送")).toBeTruthy();
		expect(screen.getByLabelText("发送")).toBeDisabled();
	});

	it("失败时保留输入并显示错误", async () => {
		render(
			<Composer
				onSend={vi.fn(async () => {
					throw new Error("boom");
				})}
				nodeConnected
				streamConnected
			/>,
		);
		fireEvent.change(screen.getByRole("textbox"), { target: { value: "x" } });
		fireEvent.click(screen.getByLabelText("发送"));
		await screen.findByText("boom");
		expect(screen.getByRole("textbox")).toHaveValue("x");
	});
});

describe("Composer 技能与命令", () => {
	const catalog = {
		skills: [{ id: "brainstorming", name: "Brainstorming", description: "" }],
		commands: [{ name: "review", description: "" }],
	};

	it("已知命令走 onSendCommand", async () => {
		const onSend = vi.fn(async () => undefined);
		const onSendCommand = vi.fn(async () => undefined);
		render(
			<Composer
				onSend={onSend}
				onSendCommand={onSendCommand}
				catalog={catalog}
				nodeConnected
				streamConnected
			/>,
		);
		fireEvent.change(screen.getByRole("textbox"), { target: { value: "/review HEAD~1" } });
		fireEvent.click(screen.getByLabelText("发送"));
		await waitFor(() => expect(onSendCommand).toHaveBeenCalledWith("review", "HEAD~1", []));
		expect(onSend).not.toHaveBeenCalled();
	});

	it("无参数命令也能发送", async () => {
		const onSend = vi.fn(async () => undefined);
		const onSendCommand = vi.fn(async () => undefined);
		render(
			<Composer
				onSend={onSend}
				onSendCommand={onSendCommand}
				catalog={catalog}
				nodeConnected
				streamConnected
			/>,
		);
		fireEvent.change(screen.getByRole("textbox"), { target: { value: "/review" } });
		fireEvent.click(screen.getByLabelText("发送"));
		await waitFor(() => expect(onSendCommand).toHaveBeenCalledWith("review", "", []));
		expect(onSend).not.toHaveBeenCalled();
	});

	it("未知斜杠文本仍走 onSend", async () => {
		const onSend = vi.fn(async () => undefined);
		const onSendCommand = vi.fn(async () => undefined);
		render(
			<Composer
				onSend={onSend}
				onSendCommand={onSendCommand}
				catalog={catalog}
				nodeConnected
				streamConnected
			/>,
		);
		fireEvent.change(screen.getByRole("textbox"), { target: { value: "/etc/hosts" } });
		fireEvent.click(screen.getByLabelText("发送"));
		await waitFor(() => expect(onSend).toHaveBeenCalledWith("/etc/hosts", []));
		expect(onSendCommand).not.toHaveBeenCalled();
	});

	it("选技能在光标处插入 @id", () => {
		render(<Composer onSend={async () => undefined} catalog={catalog} />);
		const textbox = screen.getByRole("textbox") as HTMLTextAreaElement;
		fireEvent.change(textbox, { target: { value: "hi" } });
		textbox.setSelectionRange(2, 2);
		fireEvent.click(screen.getByLabelText("选择技能或命令"));
		fireEvent.click(screen.getByText("@brainstorming"));
		expect(screen.getByRole("textbox")).toHaveValue("hi @brainstorming ");
	});

	it("选命令把草稿规范为以命令开头", () => {
		render(<Composer onSend={async () => undefined} catalog={catalog} />);
		fireEvent.change(screen.getByRole("textbox"), { target: { value: "解释这段" } });
		fireEvent.click(screen.getByLabelText("选择技能或命令"));
		fireEvent.click(screen.getByText("命令"));
		fireEvent.click(screen.getByText("/review"));
		expect(screen.getByRole("textbox")).toHaveValue("/review 解释这段");
	});
});
