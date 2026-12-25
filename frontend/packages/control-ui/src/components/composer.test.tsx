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

	it("输入框限制最大高度并可滚动", () => {
		render(<Composer onSend={async () => undefined} />);
		expect(screen.getByRole("textbox")).toHaveClass("max-h-48", "overflow-y-auto");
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

	describe("拖入附件", () => {
		const dragEvent = (types: string[], files: File[]) => ({
			dataTransfer: { types, files },
		});

		it("拖入文件时显示提示，松手后加入附件列表", () => {
			render(<Composer onSend={async () => undefined} nodeConnected streamConnected />);
			const zone = screen.getByTestId("composer-dropzone");
			const file = new File(["abc"], "a.txt");

			expect(fireEvent.dragOver(zone, dragEvent(["Files"], [file]))).toBe(false);
			expect(screen.getByText("松开添加附件")).toBeTruthy();
			fireEvent.drop(zone, dragEvent(["Files"], [file]));
			expect(screen.queryByText("松开添加附件")).toBeNull();
			expect(screen.getByText("a.txt")).toBeTruthy();
		});

		it("非文件拖拽不显示提示也不添加附件", () => {
			render(<Composer onSend={async () => undefined} nodeConnected streamConnected />);
			const zone = screen.getByTestId("composer-dropzone");
			const file = new File(["abc"], "a.txt");

			fireEvent.dragOver(zone, dragEvent(["text/plain"], [file]));
			expect(screen.queryByText("松开添加附件")).toBeNull();
			fireEvent.drop(zone, dragEvent(["text/plain"], [file]));
			expect(screen.queryByText("a.txt")).toBeNull();
		});

		it("节点离线时阻止默认打开且忽略拖入", () => {
			render(<Composer onSend={async () => undefined} nodeConnected={false} />);
			const zone = screen.getByTestId("composer-dropzone");
			const file = new File(["abc"], "a.txt");

			expect(fireEvent.dragOver(zone, dragEvent(["Files"], [file]))).toBe(false);
			expect(screen.queryByText("松开添加附件")).toBeNull();
			expect(fireEvent.drop(zone, dragEvent(["Files"], [file]))).toBe(false);
			expect(screen.queryByText("a.txt")).toBeNull();
		});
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

describe("Composer 内联技能与命令", () => {
	const catalog = {
		skills: [{ id: "brainstorming", name: "Brainstorming", description: "先发散" }],
		commands: [
			{ name: "review", description: "审查改动" },
			{ name: "init", description: "" },
		],
	};

	it("输入 / 弹出候选，默认第一项，↓ 切换后 Enter 插入且不发送", () => {
		const onSend = vi.fn(async () => undefined);
		render(<Composer onSend={onSend} catalog={catalog} nodeConnected streamConnected />);
		const textbox = screen.getByRole("textbox");

		fireEvent.change(textbox, { target: { value: "/" } });
		expect(screen.getByRole("option", { name: /\/review/ })).toHaveAttribute(
			"aria-selected",
			"true",
		);

		fireEvent.keyDown(textbox, { key: "ArrowDown" });
		expect(screen.getByRole("option", { name: /\/init/ })).toHaveAttribute("aria-selected", "true");

		fireEvent.keyDown(textbox, { key: "Enter" });
		expect(textbox).toHaveValue("/init ");
		expect(onSend).not.toHaveBeenCalled();
	});

	it("输入 @ 过滤技能，Enter 在光标处替换", () => {
		render(<Composer onSend={async () => undefined} catalog={catalog} />);
		const textbox = screen.getByRole("textbox");

		fireEvent.change(textbox, { target: { value: "hi @bra" } });
		fireEvent.keyDown(textbox, { key: "Enter" });
		expect(textbox).toHaveValue("hi @brainstorming ");
	});

	it("点击候选插入，菜单不挡输入", () => {
		render(<Composer onSend={async () => undefined} catalog={catalog} />);
		const textbox = screen.getByRole("textbox");

		fireEvent.change(textbox, { target: { value: "@bra" } });
		fireEvent.mouseDown(screen.getByRole("option", { name: /@brainstorming/ }));
		fireEvent.mouseUp(textbox);
		expect(textbox).toHaveValue("@brainstorming ");
		expect(textbox).toHaveFocus();
		expect(screen.queryByRole("listbox")).toBeNull();
	});

	it("正文中替换后光标落在空格之后，不会粘词也不重开菜单", async () => {
		render(<Composer onSend={async () => undefined} catalog={catalog} />);
		const textbox = screen.getByRole("textbox") as HTMLTextAreaElement;

		fireEvent.change(textbox, { target: { value: "hi @bra done" } });
		textbox.setSelectionRange(7, 7);
		fireEvent.keyUp(textbox);
		expect(screen.getByRole("listbox")).toBeTruthy();

		fireEvent.keyDown(textbox, { key: "Enter" });
		expect(textbox).toHaveValue("hi @brainstorming done");
		await waitFor(() => expect(textbox.selectionStart).toBe(18));

		fireEvent.keyUp(textbox);
		expect(screen.queryByRole("listbox")).toBeNull();
	});

	it("切换会话时关闭候选，Enter 不改写新会话草稿", () => {
		const view = render(
			<Composer onSend={async () => undefined} catalog={catalog} resetKey="s1" />,
		);
		fireEvent.change(screen.getByRole("textbox"), { target: { value: "@" } });
		expect(screen.getByRole("listbox")).toBeTruthy();

		view.rerender(<Composer onSend={async () => undefined} catalog={catalog} resetKey="s2" />);
		expect(screen.queryByRole("listbox")).toBeNull();

		const textbox = screen.getByRole("textbox");
		fireEvent.keyDown(textbox, { key: "Enter" });
		expect(textbox).toHaveValue("");
		expect(window.localStorage.getItem("lework-draft:s2")).toBeNull();
	});

	it("发送成功后关闭候选，空输入按 Enter 不插入 token", async () => {
		const onSend = vi.fn(async () => undefined);
		render(<Composer onSend={onSend} catalog={catalog} nodeConnected streamConnected />);
		const textbox = screen.getByRole("textbox");

		fireEvent.change(textbox, { target: { value: "hi @" } });
		expect(screen.getByRole("listbox")).toBeTruthy();
		fireEvent.click(screen.getByLabelText("发送"));
		await waitFor(() => expect(onSend).toHaveBeenCalled());
		await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());

		fireEvent.keyDown(textbox, { key: "Enter" });
		expect(textbox).toHaveValue("");
	});

	it("输入框禁用时关闭候选", () => {
		const view = render(
			<Composer onSend={async () => undefined} catalog={catalog} nodeConnected />,
		);
		fireEvent.change(screen.getByRole("textbox"), { target: { value: "@" } });
		expect(screen.getByRole("listbox")).toBeTruthy();

		view.rerender(
			<Composer onSend={async () => undefined} catalog={catalog} nodeConnected={false} />,
		);
		expect(screen.queryByRole("listbox")).toBeNull();
	});

	it("Esc 关闭后，删掉触发字符前不再弹出", () => {
		render(<Composer onSend={async () => undefined} catalog={catalog} />);
		const textbox = screen.getByRole("textbox");

		fireEvent.change(textbox, { target: { value: "@bra" } });
		fireEvent.keyDown(textbox, { key: "Escape" });
		expect(screen.queryByRole("listbox")).toBeNull();

		fireEvent.change(textbox, { target: { value: "@brai" } });
		expect(screen.queryByRole("listbox")).toBeNull();

		fireEvent.change(textbox, { target: { value: "" } });
		fireEvent.change(textbox, { target: { value: "@b" } });
		expect(screen.getByRole("listbox")).toBeTruthy();
	});

	it("正文中的 / 不弹候选，Enter 仍发送", () => {
		const onSend = vi.fn(async () => undefined);
		render(<Composer onSend={onSend} catalog={catalog} nodeConnected streamConnected />);
		const textbox = screen.getByRole("textbox");

		fireEvent.change(textbox, { target: { value: "hi /re" } });
		expect(screen.queryByRole("listbox")).toBeNull();
		fireEvent.keyDown(textbox, { key: "Enter" });
		expect(onSend).toHaveBeenCalledWith("hi /re", []);
	});

	it("输入法组词中的 Enter 不选中也不发送", () => {
		const onSend = vi.fn(async () => undefined);
		render(<Composer onSend={onSend} catalog={catalog} nodeConnected streamConnected />);
		const textbox = screen.getByRole("textbox");

		fireEvent.change(textbox, { target: { value: "@bra" } });
		fireEvent.keyDown(textbox, { key: "Enter", keyCode: 229 });
		expect(textbox).toHaveValue("@bra");
		expect(onSend).not.toHaveBeenCalled();
	});
});

describe("Composer 执行中提交", () => {
	const catalog = {
		skills: [{ id: "brainstorming", name: "Brainstorming", description: "" }],
		commands: [{ name: "review", description: "" }],
	};

	it("busy 时显示立即发送与排队发送，排队发送走 onQueueSend 并清空草稿", async () => {
		const onSend = vi.fn(async () => undefined);
		const onQueueSend = vi.fn(async () => undefined);
		render(
			<Composer
				onSend={onSend}
				onQueueSend={onQueueSend}
				busy
				catalog={catalog}
				resetKey="s1"
				nodeConnected
				streamConnected
			/>,
		);
		expect(screen.getByRole("button", { name: "立即发送" })).toBeTruthy();
		fireEvent.change(screen.getByRole("textbox"), { target: { value: "/review HEAD~1" } });
		fireEvent.click(screen.getByRole("button", { name: "排队发送" }));
		await waitFor(() =>
			expect(onQueueSend).toHaveBeenCalledWith("HEAD~1", [], undefined, "review"),
		);
		expect(onSend).not.toHaveBeenCalled();
		await waitFor(() => expect(screen.getByRole("textbox")).toHaveValue(""));
	});

	it("busy 时立即发送仍走 onSend 并保留技能引用", async () => {
		const onSend = vi.fn(async () => undefined);
		const onQueueSend = vi.fn(async () => undefined);
		render(
			<Composer
				onSend={onSend}
				onQueueSend={onQueueSend}
				busy
				catalog={catalog}
				nodeConnected
				streamConnected
			/>,
		);
		fireEvent.change(screen.getByRole("textbox"), { target: { value: "hi @brainstorming" } });
		fireEvent.click(screen.getByRole("button", { name: "立即发送" }));
		await waitFor(() =>
			expect(onSend).toHaveBeenCalledWith("hi @brainstorming", [], [{ id: "brainstorming" }]),
		);
		expect(onQueueSend).not.toHaveBeenCalled();
	});
});
