// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import type { ApiClient, NodeModelConfig, NodeView } from "@lework/api";
import { ApiError } from "@lework/api";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ControlApiProvider } from "../../context";
import { ModelsView } from "./models-view";

const node: NodeView = {
	id: "n1",
	name: "本机",
	os: "linux",
	arch: "amd64",
	agent_version: "1.0.0",
	capabilities: ["model.snapshot"],
	connected: true,
	last_seen: "",
};

const snapshot: NodeModelConfig = {
	service: {
		running: true,
		mode: "managed",
		overlayActive: true,
		managedConfig: true,
		attachOnly: false,
	},
	default: { providerID: "my-proxy", modelID: "model-a" },
	providers: [
		{
			id: "my-proxy",
			name: "自建代理",
			activation: "enabled",
			managed: true,
			hasKey: true,
			baseURL: "https://api.example.com/v1",
			modelID: "model-a",
			modelName: "模型 A",
		},
		{ id: "openai", name: "OpenAI", activation: "enabled", managed: false, hasKey: false },
	],
	models: [
		{ id: "my-proxy/model-a", providerID: "my-proxy", name: "模型 A" },
		{ id: "openai/gpt-5", providerID: "openai", name: "GPT-5" },
	],
	credentials: [{ id: "cred1", integrationID: "my-proxy", label: "默认", active: true }],
	integrations: [{ id: "anthropic", name: "Anthropic" }],
};

const stoppedSnapshot: NodeModelConfig = {
	...snapshot,
	service: {
		running: false,
		mode: "managed",
		overlayActive: false,
		managedConfig: true,
		attachOnly: false,
	},
};

const restartNeededSnapshot: NodeModelConfig = {
	...snapshot,
	service: {
		running: true,
		mode: "managed",
		overlayActive: false,
		managedConfig: true,
		attachOnly: false,
	},
};

function fakeClient(overrides: Partial<ApiClient> = {}) {
	return {
		listNodes: vi.fn().mockResolvedValue([node]),
		getNodeModelConfig: vi.fn().mockResolvedValue(snapshot),
		setNodeDefaultModel: vi.fn().mockResolvedValue({
			...snapshot,
			default: { providerID: "openai", modelID: "gpt-5" },
		}),
		saveNodeProvider: vi.fn().mockResolvedValue(snapshot),
		startOpenCode: vi.fn().mockResolvedValue(undefined),
		restartOpenCode: vi.fn().mockResolvedValue(undefined),
		...overrides,
	} as unknown as ApiClient;
}

function renderView(client: ApiClient, nodeID = "n1", onBack?: () => void) {
	return render(
		<ControlApiProvider client={client}>
			<ModelsView nodeID={nodeID} onBack={onBack} />
		</ControlApiProvider>,
	);
}

afterEach(cleanup);

describe("ModelsView", () => {
	it("lists providers and models for the selected node", async () => {
		renderView(fakeClient());

		expect((await screen.findAllByText("自建代理")).length).toBeGreaterThan(0);
		expect(screen.getAllByText("OpenAI").length).toBeGreaterThan(0);
		expect(screen.getAllByText("GPT-5").length).toBeGreaterThan(0);
		expect(screen.getAllByText("默认").length).toBeGreaterThan(0);
	});

	it("changes the default model", async () => {
		const client = fakeClient();
		renderView(client);

		const select = await screen.findByLabelText("默认模型");
		fireEvent.change(select, { target: { value: "openai/gpt-5" } });

		await waitFor(() =>
			expect(client.setNodeDefaultModel).toHaveBeenCalledWith("n1", "openai/gpt-5"),
		);
	});

	it("adds a custom OpenAI-compatible provider", async () => {
		const client = fakeClient();
		renderView(client);

		fireEvent.click(await screen.findByRole("button", { name: /自定义 OpenAI 兼容/ }));
		fireEvent.change(screen.getByLabelText("Provider ID"), { target: { value: "my-proxy-2" } });
		fireEvent.change(screen.getByLabelText("显示名称"), { target: { value: "新代理" } });
		fireEvent.change(screen.getByLabelText("Base URL"), {
			target: { value: "https://api.example.com/v1" },
		});
		fireEvent.change(screen.getByLabelText("模型 ID"), { target: { value: "model-b" } });
		fireEvent.change(screen.getByLabelText("模型显示名"), { target: { value: "模型 B" } });
		fireEvent.click(screen.getByRole("button", { name: "保存" }));

		await waitFor(() =>
			expect(client.saveNodeProvider).toHaveBeenCalledWith("n1", "my-proxy-2", {
				name: "新代理",
				baseURL: "https://api.example.com/v1",
				modelID: "model-b",
				modelName: "模型 B",
				key: undefined,
			}),
		);
	});

	it("shows the node name and no node selector", async () => {
		renderView(fakeClient());

		expect(await screen.findByText("本机 · 模型与 Provider")).toBeInTheDocument();
		expect(screen.queryByLabelText("选择电脑")).not.toBeInTheDocument();
	});

	it("asks for a node when the page is opened without one", async () => {
		const client = fakeClient();
		renderView(client, "", vi.fn());

		expect(await screen.findByText("找不到这台电脑")).toBeInTheDocument();
		expect(client.getNodeModelConfig).not.toHaveBeenCalled();
	});

	it("reports an unknown node without loading its config", async () => {
		const client = fakeClient({ listNodes: vi.fn().mockResolvedValue([]) });
		renderView(client, "gone", vi.fn());

		expect(await screen.findByText("找不到这台电脑")).toBeInTheDocument();
		expect(client.getNodeModelConfig).not.toHaveBeenCalled();
	});

	it("keeps the back entry when the node config cannot be read", async () => {
		const client = fakeClient({
			getNodeModelConfig: vi.fn().mockRejectedValue(new ApiError(503, "node_offline", "电脑离线")),
		});
		renderView(client, "n1", vi.fn());

		expect(await screen.findByText("无法读取配置")).toBeInTheDocument();
		expect(screen.getByText("返回我的电脑")).toBeInTheDocument();
	});

	it("starts OpenCode when it is not running", async () => {
		const client = fakeClient({
			getNodeModelConfig: vi.fn().mockResolvedValue(stoppedSnapshot),
		});
		renderView(client);

		const button = await screen.findByRole("button", { name: "启动 OpenCode" });
		vi.useFakeTimers();
		try {
			fireEvent.click(button);
			await vi.advanceTimersByTimeAsync(2000);

			expect(client.startOpenCode).toHaveBeenCalledWith("n1");
			expect(client.restartOpenCode).not.toHaveBeenCalled();
		} finally {
			vi.useRealTimers();
		}
	});

	it("restarts OpenCode only when the managed config is not active yet", async () => {
		const client = fakeClient({
			getNodeModelConfig: vi.fn().mockResolvedValue(restartNeededSnapshot),
		});
		renderView(client);

		expect(screen.queryByRole("button", { name: "启动 OpenCode" })).not.toBeInTheDocument();
		const button = await screen.findByRole("button", { name: "重启 OpenCode" });
		vi.useFakeTimers();
		try {
			fireEvent.click(button);
			await vi.advanceTimersByTimeAsync(2500);

			expect(client.restartOpenCode).toHaveBeenCalledWith("n1");
			expect(client.startOpenCode).not.toHaveBeenCalled();
		} finally {
			vi.useRealTimers();
		}
	});

	it("shows reload feedback when retrying a failed node lookup", async () => {
		let resolveList: (value: NodeView[]) => void = () => undefined;
		const listNodes = vi
			.fn()
			.mockRejectedValueOnce(new Error("网络不通"))
			.mockImplementationOnce(
				() =>
					new Promise<NodeView[]>((resolve) => {
						resolveList = resolve;
					}),
			);
		const client = fakeClient({ listNodes });
		renderView(client, "n1", vi.fn());

		expect(await screen.findByRole("heading", { name: "模型与 Provider" })).toBeInTheDocument();
		const refresh = screen.getByRole("button", { name: /刷新/ });
		fireEvent.click(refresh);
		await waitFor(() => expect(refresh).toBeDisabled());

		resolveList([node]);
		expect(await screen.findByText("本机 · 模型与 Provider")).toBeInTheDocument();
		expect(client.getNodeModelConfig).toHaveBeenCalledWith("n1");
	});

	it("keeps the page visible while refreshing a known node", async () => {
		let resolveList: (value: NodeView[]) => void = () => undefined;
		const listNodes = vi
			.fn()
			.mockResolvedValueOnce([node])
			.mockImplementationOnce(
				() =>
					new Promise<NodeView[]>((resolve) => {
						resolveList = resolve;
					}),
			);
		const client = fakeClient({ listNodes });
		renderView(client, "n1");

		expect(await screen.findByText("本机 · 模型与 Provider")).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: /刷新/ }));

		expect(screen.queryByText("正在加载电脑…")).not.toBeInTheDocument();
		expect(screen.getByRole("heading", { name: "本机 · 模型与 Provider" })).toBeInTheDocument();

		resolveList([node]);
		await waitFor(() => expect(listNodes).toHaveBeenCalledTimes(2));
	});

	it("keeps the config usable when the node list fails", async () => {
		const client = fakeClient({ listNodes: vi.fn().mockRejectedValue(new Error("列表不可用")) });
		renderView(client, "n1", vi.fn());

		expect(await screen.findByRole("heading", { name: "模型与 Provider" })).toBeInTheDocument();
		expect(screen.queryByText("找不到这台电脑")).not.toBeInTheDocument();
		await waitFor(() => expect(client.getNodeModelConfig).toHaveBeenCalledWith("n1"));
		expect((await screen.findAllByText("OpenAI")).length).toBeGreaterThan(0);

		fireEvent.click(screen.getByRole("button", { name: /刷新/ }));
		await waitFor(() => expect(client.getNodeModelConfig).toHaveBeenCalledTimes(2));
	});
});
