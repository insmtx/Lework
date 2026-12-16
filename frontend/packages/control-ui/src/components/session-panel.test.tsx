// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import type { UsageSessionDetail } from "@lework/api";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ControlApiProvider } from "../context";
import { focusSpeechSource } from "../speech-focus";
import type { Message, NodeView, PendingForm, PermissionRequest, Session } from "../types";
import { SessionPanel } from "./session-panel";

// xterm 需要真实终端环境，jsdom 里只验证它是否被渲染，用桩替代。
vi.mock("./terminal-panel", () => ({
	TerminalPanel: () => <div data-testid="terminal-panel" />,
}));

// 文件浏览器依赖 ControlApi，单独测试；这里只验证会话面板的接线。
vi.mock("./file-browser", () => ({
	FileBrowser: ({ initialPath, requestKey }: { initialPath?: string; requestKey?: number }) => (
		<div data-testid="file-browser" data-initial-path={initialPath} data-request-key={requestKey} />
	),
}));

const noop = async () => undefined;

const node: NodeView = {
	id: "n1",
	name: "node",
	os: "linux",
	arch: "x64",
	agent_version: "1.0.0",
	capabilities: [],
	connected: true,
	last_seen: "",
};

function renderPanel(
	session: Session | null,
	offline = false,
	extra: {
		permissions?: PermissionRequest[];
		forms?: PendingForm[];
		messages?: Message[];
		node?: NodeView;
		client?: unknown;
		archived?: boolean;
		onToggleArchived?: () => void;
		onRefresh?: () => void;
		usage?: UsageSessionDetail | null;
	} = {},
) {
	render(
		<ControlApiProvider client={(extra.client ?? {}) as never}>
			<SessionPanel
				node={extra.node ?? node}
				session={session}
				messages={extra.messages ?? []}
				permissions={extra.permissions ?? []}
				forms={extra.forms ?? []}
				streamConnected
				loadingMessages={false}
				interrupting={false}
				onSend={noop}
				onInterrupt={noop}
				onSubmitForm={noop}
				onCancelForm={noop}
				onResolvePermission={noop}
				onRefresh={extra.onRefresh ?? (() => undefined)}
				hasOlder={false}
				loadingOlder={false}
				onLoadOlder={noop}
				offline={offline}
				archived={extra.archived ?? false}
				onToggleArchived={extra.onToggleArchived}
				usage={extra.usage}
			/>
		</ControlApiProvider>,
	);
}

afterEach(cleanup);

describe("SessionPanel 引擎入口", () => {
	it("codex 会话不渲染终端页签，并显示引擎徽标", () => {
		renderPanel({ id: "thr_1", engine: "codex" });

		expect(screen.queryByRole("button", { name: /终端/ })).toBeNull();
		expect(screen.getByText("Codex")).toBeTruthy();
		expect(screen.getByLabelText("发送")).toBeTruthy();
	});

	it("opencode 会话保留终端页签", () => {
		renderPanel({ id: "ses_1", engine: "opencode" });

		expect(screen.getByRole("button", { name: /终端/ })).toBeTruthy();
		expect(screen.getByText("OpenCode")).toBeTruthy();
	});

	it("离线时禁用输入", () => {
		renderPanel({ id: "ses_1", engine: "opencode" }, true);

		expect(screen.getByLabelText("发送")).toBeDisabled();
	});

	it("未选择会话时显示中文空态", () => {
		renderPanel(null);

		expect(screen.getByText("未选择会话")).toBeTruthy();
	});

	it("离线时禁用审批与表单", () => {
		const permissions: PermissionRequest[] = [
			{ id: "perm-1", sessionID: "ses_1", action: "bash", resources: [] },
		];
		const forms: PendingForm[] = [{ id: "form-1", session_id: "ses_1", title: "问题", fields: [] }];

		renderPanel({ id: "ses_1", engine: "opencode", directory: "/work" }, true, {
			permissions,
			forms,
		});

		expect(screen.getByText("允许一次").closest("button")).toBeDisabled();
		expect(screen.getByText("拒绝").closest("button")).toBeDisabled();
		expect(screen.getByText("提交").closest("button")).toBeDisabled();
	});

	it("节点声明 model.list 时显示模型入口，空列表给出提示", async () => {
		const client = {
			listNodeModels: vi.fn().mockResolvedValue({ models: [], default: null }),
		};
		renderPanel({ id: "ses_1", engine: "opencode", directory: "/work" }, false, {
			node: { ...node, capabilities: ["model.list"] },
			client,
		});

		fireEvent.click(screen.getByText("模型"));

		expect(await screen.findByText("该引擎没有可用模型")).toBeTruthy();
		expect(client.listNodeModels).toHaveBeenCalledWith("n1", "opencode", "/work");
	});
});

describe("SessionPanel file links", () => {
	it("提示条跳回原文后从文件 tab 切回对话 tab", () => {
		renderPanel({ id: "s1", title: "会话", directory: "/repo" });

		fireEvent.click(screen.getByRole("button", { name: /文件/ }));
		expect(screen.getByTestId("file-browser")).toBeTruthy();

		act(() => focusSpeechSource());

		expect(screen.queryByTestId("file-browser")).toBeNull();
	});

	it("点击消息里的文件路径切到文件 tab 并带上路径", () => {
		renderPanel({ id: "s1", title: "会话", directory: "/repo" }, false, {
			messages: [{ id: "m1", role: "assistant", text: "见 src/a.ts 即可" }],
		});

		fireEvent.click(screen.getByRole("link", { name: "src/a.ts" }));

		expect(screen.getByTestId("file-browser")).toHaveAttribute("data-initial-path", "src/a.ts");
	});
});

describe("SessionPanel 归档", () => {
	it("顶栏归档按钮显示状态并触发切换", () => {
		const onToggleArchived = vi.fn();
		renderPanel({ id: "s1", title: "会话", directory: "/repo" }, false, {
			archived: true,
			onToggleArchived,
		});

		const button = screen.getByLabelText("取消归档");
		expect(button).toHaveAttribute("aria-pressed", "true");
		fireEvent.click(button);
		expect(onToggleArchived).toHaveBeenCalledTimes(1);
	});
});

describe("SessionPanel 重命名", () => {
	it("点击标题编辑，回车保存", async () => {
		const renameSession = vi.fn().mockResolvedValue(undefined);
		renderPanel({ id: "s1", title: "旧标题", directory: "/repo" }, false, {
			client: { renameSession },
		});

		fireEvent.click(screen.getByText("旧标题"));
		const input = screen.getByLabelText("会话标题");
		fireEvent.change(input, { target: { value: "新标题" } });
		fireEvent.keyDown(input, { key: "Enter" });

		await waitFor(() => expect(renameSession).toHaveBeenCalledWith("n1", "s1", "新标题"));
		await waitFor(() => expect(screen.queryByLabelText("会话标题")).toBeNull());
	});

	it("空标题不提交，恢复原标题", async () => {
		const renameSession = vi.fn();
		renderPanel({ id: "s1", title: "旧标题", directory: "/repo" }, false, {
			client: { renameSession },
		});

		fireEvent.click(screen.getByText("旧标题"));
		fireEvent.change(screen.getByLabelText("会话标题"), { target: { value: "  " } });
		fireEvent.blur(screen.getByLabelText("会话标题"));

		expect(renameSession).not.toHaveBeenCalled();
		expect(screen.getByText("旧标题")).toBeTruthy();
	});

	it("未命名会话显示 id，编辑框从空开始", () => {
		const renameSession = vi.fn();
		renderPanel({ id: "s1", directory: "/repo" }, false, { client: { renameSession } });

		fireEvent.click(screen.getByRole("button", { name: "s1" }));

		expect(screen.getByLabelText("会话标题")).toHaveValue("");
	});

	it("保存失败保留输入并显示错误", async () => {
		const renameSession = vi.fn().mockRejectedValue(new Error("boom"));
		renderPanel({ id: "s1", title: "旧标题", directory: "/repo" }, false, {
			client: { renameSession },
		});

		fireEvent.click(screen.getByText("旧标题"));
		const input = screen.getByLabelText("会话标题");
		fireEvent.change(input, { target: { value: "新标题" } });
		fireEvent.keyDown(input, { key: "Enter" });

		expect(await screen.findByText("boom")).toBeTruthy();
		expect(screen.getByLabelText("会话标题")).toHaveValue("新标题");
	});

	it("回车后失焦只提交一次", async () => {
		const renameSession = vi.fn().mockResolvedValue(undefined);
		renderPanel({ id: "s1", title: "旧标题", directory: "/repo" }, false, {
			client: { renameSession },
		});

		fireEvent.click(screen.getByText("旧标题"));
		const input = screen.getByLabelText("会话标题");
		fireEvent.change(input, { target: { value: "新标题" } });
		fireEvent.keyDown(input, { key: "Enter" });
		fireEvent.blur(input);

		await waitFor(() => expect(renameSession).toHaveBeenCalledTimes(1));
	});

	it("失焦且有变化时保存并刷新", async () => {
		const renameSession = vi.fn().mockResolvedValue(undefined);
		const onRefresh = vi.fn();
		renderPanel({ id: "s1", title: "旧标题", directory: "/repo" }, false, {
			client: { renameSession },
			onRefresh,
		});

		fireEvent.click(screen.getByText("旧标题"));
		const input = screen.getByLabelText("会话标题");
		fireEvent.change(input, { target: { value: "新标题" } });
		fireEvent.blur(input);

		await waitFor(() => expect(renameSession).toHaveBeenCalledWith("n1", "s1", "新标题"));
		expect(onRefresh).toHaveBeenCalled();
	});

	it("标题没变化时失焦不提交", async () => {
		const renameSession = vi.fn();
		renderPanel({ id: "s1", title: "旧标题", directory: "/repo" }, false, {
			client: { renameSession },
		});

		fireEvent.click(screen.getByText("旧标题"));
		fireEvent.blur(screen.getByLabelText("会话标题"));

		expect(renameSession).not.toHaveBeenCalled();
		expect(screen.getByText("旧标题")).toBeTruthy();
	});

	it("Esc 取消不提交", async () => {
		const renameSession = vi.fn();
		renderPanel({ id: "s1", title: "旧标题", directory: "/repo" }, false, {
			client: { renameSession },
		});

		fireEvent.click(screen.getByText("旧标题"));
		const input = screen.getByLabelText("会话标题");
		fireEvent.change(input, { target: { value: "新标题" } });
		fireEvent.keyDown(input, { key: "Escape" });

		expect(renameSession).not.toHaveBeenCalled();
		expect(screen.getByText("旧标题")).toBeTruthy();
	});
});

describe("SessionPanel 用量", () => {
	const usage: UsageSessionDetail = {
		session: {
			node_id: "n1",
			session_id: "s1",
			project_key: "demo",
			title: "旧标题",
			engine: "opencode",
			turn_count: 3,
			runtime_ms: 3_900_000,
			input_tokens: 12_000,
			output_tokens: 3_000,
			reasoning_tokens: 0,
			cache_read_tokens: 0,
			cache_write_tokens: 0,
			costs: [{ currency: "CNY", micros: 120_000 }],
			tokens_known: true,
			cost_known: true,
			last_seen_at: "",
		},
		totals: {
			turns: 3,
			runtime_ms: 3_900_000,
			sessions: 1,
			input_tokens: 12_000,
			output_tokens: 3_000,
			reasoning_tokens: 0,
			cache_read_tokens: 0,
			cache_write_tokens: 0,
			costs: [{ currency: "CNY", micros: 120_000 }],
		},
		computed: {
			input_tokens: 12_000,
			output_tokens: 3_000,
			reasoning_tokens: 0,
			cache_read_tokens: 0,
			cache_write_tokens: 0,
			cost_micros: 120_000,
			cost_currency: "CNY",
		},
		synced_at: "",
		last_seen_at: "",
	};

	it("有派生用量时显示轮次、时长与成本", () => {
		renderPanel({ id: "s1", title: "旧标题" }, false, { usage });

		expect(screen.getByText(/3 轮/)).toBeTruthy();
		expect(screen.getByText(/累计 1h5m/)).toBeTruthy();
		expect(screen.getByText(/1.5万 tokens/)).toBeTruthy();
		expect(screen.getByText("¥0.12")).toBeTruthy();
	});

	it("尚未采集时不显示用量行", () => {
		renderPanel({ id: "s1", title: "旧标题" });

		expect(screen.queryByText(/累计/)).toBeNull();
	});
});
