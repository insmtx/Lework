// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Message } from "../types";
import { Conversation } from "./conversation";

const noop = async () => undefined;

function conversationNode(
	sessionID: string,
	messages: Message[] = [],
	onSend: (text: string, files: File[]) => Promise<void> = noop,
	fileLinks?: { directory: string; onOpenFile: (path: string) => void },
	older?: {
		hasOlder?: boolean;
		loadingOlder?: boolean;
		onLoadOlder?: () => Promise<void>;
	},
) {
	return (
		<Conversation
			sessionID={sessionID}
			nodeID="n"
			messages={messages}
			permissions={[]}
			forms={[]}
			onSend={onSend}
			onInterrupt={noop}
			onSubmitForm={noop}
			onCancelForm={noop}
			onResolvePermission={noop}
			interrupting={false}
			loading={false}
			streamConnected
			nodeConnected
			hasOlder={older?.hasOlder ?? false}
			loadingOlder={older?.loadingOlder ?? false}
			onLoadOlder={older?.onLoadOlder ?? noop}
			directory={fileLinks?.directory}
			onOpenFile={fileLinks?.onOpenFile}
		/>
	);
}

function renderConversation(messages: Message[]) {
	render(conversationNode("s1", messages));
}

afterEach(() => {
	cleanup();
	window.localStorage.clear();
	delete (window as Window & { leworkDesktop?: unknown }).leworkDesktop;
});

describe("Conversation links", () => {
	it("点击助手回复中的链接时用外部浏览器打开", () => {
		const openExternal = vi.fn().mockResolvedValue(true);
		(window as Window & { leworkDesktop?: { openExternal: typeof openExternal } }).leworkDesktop = {
			openExternal,
		};

		renderConversation([
			{ id: "m1", role: "assistant", text: "See [docs](https://example.com/docs)." },
		]);

		fireEvent.click(screen.getByRole("link", { name: "docs" }));

		expect(openExternal).toHaveBeenCalledWith("https://example.com/docs");
	});
});

describe("Conversation synthetic events", () => {
	it("后台 shell 事件渲染成卡片而不是原始 XML", () => {
		renderConversation([
			{
				id: "s1",
				role: "synthetic",
				text: [
					'<background-result kind="shell" id="sh_1" state="completed" command="echo hi">',
					"hi",
					"</background-result>",
				].join("\n"),
			},
		]);

		expect(screen.getByText("Shell")).toBeTruthy();
		expect(screen.getByText("echo hi")).toBeTruthy();
		expect(screen.getByText("hi")).toBeTruthy();
		expect(screen.queryByText(/<background-result/)).toBeNull();
	});

	it("普通 synthetic Markdown 仍然按正文渲染", () => {
		renderConversation([{ id: "s2", role: "synthetic", text: "**提示**\n\n正文" }]);

		expect(screen.getByText("提示").tagName).toBe("STRONG");
		expect(screen.getByText("正文")).toBeTruthy();
	});

	it("隐藏过程时 synthetic 事件不展示", () => {
		window.localStorage.setItem(
			"lework-display-prefs",
			JSON.stringify({ processDisplay: "hidden" }),
		);
		renderConversation([
			{
				id: "s1",
				role: "synthetic",
				text: [
					'<background-result kind="shell" id="sh_1" state="completed" command="echo hi">',
					"hi",
					"</background-result>",
				].join("\n"),
			},
		]);

		expect(screen.queryByText("事件")).toBeNull();
		expect(screen.queryByText("Shell")).toBeNull();
	});
});

describe("Conversation copy", () => {
	it("复制完整内容时写入原始 Markdown", async () => {
		const writeText = vi.fn().mockResolvedValue(undefined);
		Object.defineProperty(navigator, "clipboard", {
			value: { writeText },
			configurable: true,
		});

		renderConversation([{ id: "m1", role: "assistant", text: "**粗体**" }]);
		fireEvent.click(screen.getByRole("button", { name: "复制完整内容 Markdown" }));
		await Promise.resolve();

		expect(writeText).toHaveBeenCalledWith("**粗体**");
	});

	it("用户消息也提供复制按钮并展示时间", async () => {
		const writeText = vi.fn().mockResolvedValue(undefined);
		Object.defineProperty(navigator, "clipboard", {
			value: { writeText },
			configurable: true,
		});
		const createdAt = new Date(2020, 0, 2, 3, 4).getTime();

		renderConversation([
			{ id: "u1", role: "user", text: "你好", time: { created: createdAt } },
			{ id: "a1", role: "assistant", text: "收到", time: { created: createdAt } },
		]);
		fireEvent.click(screen.getByRole("button", { name: "复制内容" }));
		await Promise.resolve();

		expect(writeText).toHaveBeenCalledWith("你好");
		expect(screen.getAllByText("2020年1月2日 03:04")).toHaveLength(2);
	});
});

describe("Conversation attachments", () => {
	it("只有附件也能发送，并随 onSend 传出文件", async () => {
		const onSend = vi.fn(async () => undefined);
		render(conversationNode("s1", [], onSend));
		const file = new File(["abc"], "a.txt");
		fireEvent.change(screen.getByTestId("attachment-input"), { target: { files: [file] } });
		fireEvent.click(screen.getByLabelText("发送"));
		await Promise.resolve();
		expect(onSend).toHaveBeenCalledWith("", [file]);
	});

	it("切换会话清空已选附件", () => {
		const view = render(conversationNode("s1"));
		const file = new File(["abc"], "a.txt");
		fireEvent.change(screen.getByTestId("attachment-input"), { target: { files: [file] } });
		expect(screen.getByText("a.txt")).toBeTruthy();
		view.rerender(conversationNode("s2"));
		expect(screen.queryByText("a.txt")).toBeNull();
	});
});

describe("Conversation file links", () => {
	it("点击助手回复里的文件路径时交给 onOpenFile", () => {
		const onOpenFile = vi.fn();
		render(
			conversationNode("s1", [{ id: "m1", role: "assistant", text: "见 src/a.ts 即可" }], noop, {
				directory: "/repo",
				onOpenFile,
			}),
		);

		fireEvent.click(screen.getByRole("link", { name: "src/a.ts" }));

		expect(onOpenFile).toHaveBeenCalledWith("src/a.ts");
	});
});

describe("Conversation reasoning", () => {
	const withReasoning: Message = {
		id: "m1",
		role: "assistant",
		text: "答案",
		parts: [{ type: "reasoning", text: "先想一步" }],
	};

	it("默认展示思考过程", () => {
		renderConversation([withReasoning]);
		expect(screen.getByText("思考过程")).toBeTruthy();
		expect(screen.getByText("先想一步")).toBeTruthy();
	});

	it("hidden 偏好下不渲染思考过程", async () => {
		window.localStorage.setItem(
			"lework-display-prefs",
			JSON.stringify({ processDisplay: "hidden" }),
		);
		renderConversation([withReasoning]);

		await waitFor(() => expect(screen.queryByText("思考过程")).toBeNull());
		window.localStorage.clear();
	});
});

describe("Conversation scroll to latest", () => {
	it("上翻后出现回到最新按钮，点击后回到底部并隐藏", async () => {
		renderConversation([
			{ id: "m1", role: "assistant", text: "第一条" },
			{ id: "m2", role: "assistant", text: "第二条" },
		]);

		const log = screen.getByRole("log");
		Object.defineProperty(log, "scrollHeight", { value: 1000, configurable: true });
		Object.defineProperty(log, "clientHeight", { value: 400, configurable: true });
		log.scrollTop = 100;
		fireEvent.scroll(log);

		const button = await screen.findByRole("button", { name: "回到最新" });
		fireEvent.click(button);

		expect(log.scrollTop).toBe(1000);
		expect(screen.queryByRole("button", { name: "回到最新" })).toBeNull();
	});

	it("停留在底部时不显示按钮", () => {
		renderConversation([{ id: "m1", role: "assistant", text: "第一条" }]);
		expect(screen.queryByRole("button", { name: "回到最新" })).toBeNull();
	});

	it("消息条数不变、只有流式文本变长时仍贴底", () => {
		const view = render(conversationNode("s1", [{ id: "m1", role: "assistant", text: "输" }]));
		const log = screen.getByRole("log");
		let height = 1000;
		Object.defineProperty(log, "scrollHeight", { get: () => height, configurable: true });
		Object.defineProperty(log, "clientHeight", { value: 400, configurable: true });

		height = 1400;
		view.rerender(conversationNode("s1", [{ id: "m1", role: "assistant", text: "输出变长了" }]));

		expect(log.scrollTop).toBe(1400);
	});

	it("切换会话时即使上一个会话上翻过也定位到末尾", async () => {
		const view = render(conversationNode("s1", [{ id: "m1", role: "assistant", text: "旧会话" }]));
		const log = screen.getByRole("log");
		Object.defineProperty(log, "scrollHeight", { value: 1000, configurable: true });
		Object.defineProperty(log, "clientHeight", { value: 400, configurable: true });
		log.scrollTop = 100;
		fireEvent.scroll(log);
		await screen.findByRole("button", { name: "回到最新" });

		view.rerender(conversationNode("s2", [{ id: "m2", role: "assistant", text: "新会话" }]));

		expect(log.scrollTop).toBe(1000);
		expect(screen.queryByRole("button", { name: "回到最新" })).toBeNull();
	});

	it("滚动到顶部附近自动加载更早消息，同一请求不重复触发", async () => {
		let finish!: () => void;
		const onLoadOlder = vi.fn(
			() =>
				new Promise<void>((resolve) => {
					finish = resolve;
				}),
		);
		render(
			conversationNode("s1", [{ id: "m1", role: "assistant", text: "第一条" }], noop, undefined, {
				hasOlder: true,
				onLoadOlder,
			}),
		);
		const log = screen.getByRole("log");
		Object.defineProperty(log, "scrollHeight", { value: 1000, configurable: true });
		Object.defineProperty(log, "clientHeight", { value: 400, configurable: true });
		log.scrollTop = 0;
		fireEvent.scroll(log);
		fireEvent.scroll(log);

		expect(onLoadOlder).toHaveBeenCalledTimes(1);
		expect(screen.getByText("加载更早的消息")).toBeTruthy();
		finish();
		await waitFor(() => expect(onLoadOlder).toHaveBeenCalledTimes(1));
	});

	it("远离顶部时滚动不自动加载更早消息", () => {
		const onLoadOlder = vi.fn(noop);
		render(
			conversationNode("s1", [{ id: "m1", role: "assistant", text: "第一条" }], noop, undefined, {
				hasOlder: true,
				onLoadOlder,
			}),
		);
		const log = screen.getByRole("log");
		Object.defineProperty(log, "scrollHeight", { value: 1000, configurable: true });
		Object.defineProperty(log, "clientHeight", { value: 400, configurable: true });
		log.scrollTop = 300;
		fireEvent.scroll(log);

		expect(onLoadOlder).not.toHaveBeenCalled();
	});

	it("加载更早一页插入上方内容时保持当前视口位置", () => {
		const view = render(
			conversationNode("s1", [
				{ id: "m1", role: "assistant", text: "第一条" },
				{ id: "m2", role: "assistant", text: "第二条" },
			]),
		);
		const log = screen.getByRole("log");
		let height = 1000;
		Object.defineProperty(log, "scrollHeight", { get: () => height, configurable: true });
		Object.defineProperty(log, "clientHeight", { value: 400, configurable: true });
		log.scrollTop = 100;
		fireEvent.scroll(log);

		height = 1400;
		view.rerender(
			conversationNode("s1", [
				{ id: "m0", role: "assistant", text: "更早的一条" },
				{ id: "m1", role: "assistant", text: "第一条" },
				{ id: "m2", role: "assistant", text: "第二条" },
			]),
		);

		expect(log.scrollTop).toBe(500);
	});
});

describe("Conversation tool display", () => {
	const withTool: Message = {
		id: "m1",
		role: "assistant",
		text: "跑一下",
		parts: [
			{
				type: "tool",
				tool: "bash",
				callID: "c1",
				state: { status: "completed", input: { command: "pnpm test" } },
			},
		],
	};

	it("展开偏好下已完成卡片默认展开", async () => {
		window.localStorage.setItem(
			"lework-display-prefs",
			JSON.stringify({ toolDisplay: "expanded" }),
		);
		renderConversation([withTool]);

		await waitFor(() =>
			expect(
				screen
					.getByRole("button", { name: "展开或收起工具调用详情" })
					.getAttribute("aria-expanded"),
			).toBe("true"),
		);
	});

	it("隐藏偏好下不渲染普通工具", async () => {
		window.localStorage.setItem("lework-display-prefs", JSON.stringify({ toolDisplay: "hidden" }));
		renderConversation([withTool]);

		await waitFor(() =>
			expect(screen.queryByRole("button", { name: "展开或收起工具调用详情" })).toBeNull(),
		);
	});

	it("隐藏工具和思考时，连续的过程消息合并成一行计数", () => {
		window.localStorage.setItem(
			"lework-display-prefs",
			JSON.stringify({ toolDisplay: "hidden", processDisplay: "hidden" }),
		);
		renderConversation([
			{
				id: "m1",
				role: "assistant",
				parts: [
					{
						type: "reasoning",
						text: "先看目录结构",
						timing: { kind: "reasoning", duration_ms: 800 },
					},
					{
						type: "tool",
						tool: "bash",
						callID: "c1",
						state: { status: "completed", input: { command: "ls" } },
						timing: { kind: "tool", category: "shell", duration_ms: 1200 },
					},
				],
			},
			{
				id: "m2",
				role: "assistant",
				parts: [
					{
						type: "tool",
						tool: "read",
						callID: "c2",
						state: { status: "completed", input: { filePath: "a.ts" } },
						timing: { kind: "tool", category: "read", duration_ms: 300 },
					},
				],
			},
		]);

		expect(screen.getByText("1 次读取 300ms · 1 次命令 1.2s · 1 段思考 800ms")).toBeTruthy();
		expect(screen.queryByText("助手")).toBeNull();
	});

	it("正文把过程计数切成两段", () => {
		window.localStorage.setItem(
			"lework-display-prefs",
			JSON.stringify({ toolDisplay: "hidden", processDisplay: "hidden" }),
		);
		renderConversation([
			{
				id: "m1",
				role: "assistant",
				parts: [
					{
						type: "tool",
						tool: "bash",
						callID: "c1",
						state: { status: "completed", input: { command: "ls" } },
						timing: { kind: "tool", category: "shell", duration_ms: 500 },
					},
				],
			},
			{ id: "m2", role: "assistant", text: "完成", parts: [{ type: "text", text: "完成" }] },
			{
				id: "m3",
				role: "assistant",
				parts: [
					{
						type: "tool",
						tool: "bash",
						callID: "c2",
						state: { status: "completed", input: { command: "pwd" } },
						timing: { kind: "tool", category: "shell", duration_ms: 500 },
					},
				],
			},
		]);

		expect(screen.getAllByText("1 次命令 500ms")).toHaveLength(2);
	});

	it("隐藏工具但仍展示思考时保留这条消息", () => {
		window.localStorage.setItem(
			"lework-display-prefs",
			JSON.stringify({ toolDisplay: "hidden", processDisplay: "brief" }),
		);
		renderConversation([
			{
				id: "m1",
				role: "assistant",
				parts: [
					{ type: "reasoning", text: "先看目录结构" },
					{ type: "tool", tool: "bash", callID: "c1" },
				],
			},
		]);

		expect(screen.getByText("思考过程")).toBeTruthy();
	});
});

describe("Conversation queue", () => {
	it("展示排队消息，队首暂停时可手动发送，其余可取消", async () => {
		const onCancel = vi.fn(async () => undefined);
		const onSendNow = vi.fn(async () => undefined);
		render(
			<Conversation
				sessionID="s1"
				nodeID="n"
				messages={[]}
				permissions={[]}
				forms={[]}
				onSend={noop}
				queuedPrompts={[
					{
						id: "q1",
						text: "第一条",
						status: "paused",
						error: "上一轮失败",
						created_at: "2026-12-15T00:00:00Z",
					},
					{ id: "q2", text: "第二条", status: "pending", created_at: "2026-12-15T00:00:01Z" },
				]}
				onCancelQueued={onCancel}
				onSendQueuedNow={onSendNow}
				onInterrupt={noop}
				onSubmitForm={noop}
				onCancelForm={noop}
				onResolvePermission={noop}
				interrupting={false}
				loading={false}
				streamConnected
				nodeConnected
				hasOlder={false}
				loadingOlder={false}
				onLoadOlder={noop}
			/>,
		);

		expect(screen.getByText(/排队消息 · 2/)).toBeTruthy();
		expect(screen.getByText(/第一条/)).toBeTruthy();
		fireEvent.click(screen.getAllByRole("button", { name: "发送" })[0] as HTMLElement);
		await waitFor(() => expect(onSendNow).toHaveBeenCalledWith("q1"));
		const cancelButtons = screen.getAllByRole("button", { name: "取消" });
		fireEvent.click(cancelButtons[1] as HTMLElement);
		await waitFor(() => expect(onCancel).toHaveBeenCalledWith("q2"));
	});
});
