// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
	createClaim: vi.fn(),
	deleteNode: vi.fn(),
	clearServerBaseURL: vi.fn(),
}));

vi.mock("../context", () => ({
	useControlApi: () => ({
		client: {
			createClaim: mocks.createClaim,
			deleteNode: mocks.deleteNode,
		},
	}),
}));

vi.mock("@lework/store", () => ({
	clearServerBaseURL: mocks.clearServerBaseURL,
}));

import { DesktopModeSettings } from "./desktop-mode-settings";

type DesktopStub = {
	getMode: ReturnType<typeof vi.fn>;
	setMode: ReturnType<typeof vi.fn>;
	getLocalNodeState: ReturnType<typeof vi.fn>;
	joinLocalNode: ReturnType<typeof vi.fn>;
	stopLocalNode: ReturnType<typeof vi.fn>;
	clearLocalNode: ReturnType<typeof vi.fn>;
};

function installBridge(overrides: Partial<DesktopStub> = {}): DesktopStub {
	const bridge: DesktopStub = {
		getMode: vi.fn().mockResolvedValue({ mode: "remote", localAvailable: true, platform: "linux" }),
		setMode: vi.fn().mockResolvedValue(undefined),
		getLocalNodeState: vi.fn().mockResolvedValue({ phase: "idle" }),
		joinLocalNode: vi.fn(),
		stopLocalNode: vi.fn(),
		clearLocalNode: vi.fn().mockResolvedValue(undefined),
		...overrides,
	};
	(window as unknown as { leworkDesktop?: unknown }).leworkDesktop = bridge;
	return bridge;
}

beforeEach(() => {
	mocks.createClaim.mockReset().mockResolvedValue({ code: "ABC12", node_name: "", expires_at: "" });
	mocks.deleteNode.mockReset().mockResolvedValue(null);
	mocks.clearServerBaseURL.mockReset();
});

afterEach(() => {
	cleanup();
	delete (window as unknown as { leworkDesktop?: unknown }).leworkDesktop;
});

describe("DesktopModeSettings", () => {
	it("renders nothing without the desktop bridge", () => {
		const { container } = render(<DesktopModeSettings />);
		expect(container.innerHTML).toBe("");
	});

	it("joins the current control plane with a claim code", async () => {
		const bridge = installBridge({
			joinLocalNode: vi.fn().mockResolvedValue({ phase: "running", nodeID: "node_2" }),
		});
		render(<DesktopModeSettings />);

		fireEvent.click(await screen.findByRole("button", { name: "将本机加入控制面" }));

		await waitFor(() => expect(bridge.joinLocalNode).toHaveBeenCalledWith("ABC12"));
		expect(mocks.createClaim).toHaveBeenCalledTimes(1);
		expect(await screen.findByText("已加入（node_2）")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "停止本机节点" })).toBeInTheDocument();
	});

	it("stops the local node and deletes its server record after confirmation", async () => {
		const bridge = installBridge({
			getLocalNodeState: vi.fn().mockResolvedValue({ phase: "running", nodeID: "node_1" }),
			stopLocalNode: vi.fn().mockResolvedValue({ nodeID: "node_1" }),
		});
		render(<DesktopModeSettings />);

		fireEvent.click(await screen.findByRole("button", { name: "停止本机节点" }));
		expect(screen.getByText("停止本机节点", { selector: "h2" })).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: "确认停止" }));

		await waitFor(() => expect(mocks.deleteNode).toHaveBeenCalledWith("node_1"));
		expect(bridge.stopLocalNode).toHaveBeenCalledTimes(1);
		expect(await screen.findByText("已停止本机节点并删除控制面节点记录。")).toBeInTheDocument();
	});

	it("switches mode after confirmation and reloads", async () => {
		const bridge = installBridge();
		const onReload = vi.fn();
		render(<DesktopModeSettings onReload={onReload} />);

		fireEvent.click(await screen.findByRole("button", { name: "切换到单机模式" }));
		fireEvent.click(screen.getByRole("button", { name: "确认切换" }));

		await waitFor(() => expect(bridge.setMode).toHaveBeenCalledWith("local"));
		expect(mocks.clearServerBaseURL).toHaveBeenCalledTimes(1);
		expect(onReload).toHaveBeenCalledTimes(1);
	});

	it("blocks switching to standalone mode on macOS", async () => {
		installBridge({
			getMode: vi
				.fn()
				.mockResolvedValue({ mode: "remote", localAvailable: false, platform: "darwin" }),
		});
		render(<DesktopModeSettings />);

		fireEvent.click(await screen.findByRole("button", { name: "切换到单机模式" }));
		expect(
			await screen.findByText("macOS 暂不支持单机模式，请使用连接服务器模式"),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "确认切换" })).toBeDisabled();
	});
});
