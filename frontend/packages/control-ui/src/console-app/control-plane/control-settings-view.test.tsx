// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const storeMock = vi.hoisted(() => ({ isPrivateDeployment: false }));
const cacheMock = vi.hoisted(() => ({
	status: { offline: false, lastSyncedAt: null as number | null },
}));
const meMock = vi.hoisted(() =>
	vi.fn().mockResolvedValue({
		kind: "user",
		role: "admin",
		user: { id: "u1", email: "admin@example.com" },
	}),
);
const changePasswordMock = vi.hoisted(() => vi.fn().mockResolvedValue(null));
const speechStorageMock = vi.hoisted(() => ({
	voice: null as string | null,
	rate: null as number | null,
	writeVoice: vi.fn(),
	writeRate: vi.fn(),
}));

vi.mock("../../context", () => ({
	useControlApi: () => ({
		client: {
			me: meMock,
			logout: vi.fn().mockResolvedValue(null),
			changePassword: changePasswordMock,
		},
		cache: {
			getStatus: () => cacheMock.status,
			subscribe: () => () => undefined,
			hasCache: async () => false,
			clear: async () => undefined,
			markOffline: () => undefined,
			pruneStale: async () => undefined,
			prefetch: async () => undefined,
		},
	}),
}));
vi.mock("@lework/store", () => ({
	get isPrivateDeployment() {
		return storeMock.isPrivateDeployment;
	},
	readServerAddress: async () => "https://cp.example.com/v1",
	readServerBaseURL: () => "https://cp.example.com/v1",
	saveServerBaseURL: vi.fn(),
	testServerConnection: vi.fn(),
	readStoredSpeechVoice: () => speechStorageMock.voice,
	readStoredSpeechRate: () => speechStorageMock.rate,
	writeStoredSpeechVoice: speechStorageMock.writeVoice,
	writeStoredSpeechRate: speechStorageMock.writeRate,
}));

import { ControlSettingsView } from "./control-settings-view";

const idleState = {
	currentVersion: "1.2.3",
	phase: "idle" as const,
	message: "准备检查更新",
	canCheck: true,
	canRestart: false,
};

function installBridge(
	overrides: {
		getState?: ReturnType<typeof vi.fn>;
		clearLocalNode?: ReturnType<typeof vi.fn>;
	} = {},
) {
	const bridge = {
		getState: vi.fn().mockResolvedValue(idleState),
		checkForUpdates: vi
			.fn()
			.mockResolvedValue({ ...idleState, phase: "up-to-date", message: "已是最新版本" }),
		quitAndInstall: vi.fn().mockResolvedValue(true),
		openExternal: vi.fn().mockResolvedValue(true),
		subscribe: vi.fn(() => () => undefined),
		...overrides,
	};
	(window as Window & { leworkDesktop?: unknown }).leworkDesktop = bridge;
	return bridge;
}

beforeEach(() => {
	cacheMock.status = { offline: false, lastSyncedAt: null };
	meMock.mockResolvedValue({
		kind: "user",
		role: "admin",
		user: { id: "u1", email: "admin@example.com" },
	});
	speechStorageMock.voice = null;
	speechStorageMock.rate = null;
	speechStorageMock.writeVoice.mockClear();
	speechStorageMock.writeRate.mockClear();
	changePasswordMock.mockClear();
});

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
	window.localStorage.clear();
	document.documentElement.style.fontSize = "";
	delete (window as Window & { leworkDesktop?: unknown }).leworkDesktop;
	storeMock.isPrivateDeployment = false;
});

describe("ControlSettingsView", () => {
	it("persists the speech rate and voice locally", async () => {
		render(<ControlSettingsView />);

		expect(await screen.findByText("语音")).toBeTruthy();
		fireEvent.click(screen.getByRole("button", { name: "较快" }));
		expect(speechStorageMock.writeRate).toHaveBeenCalledWith(1.25);

		fireEvent.change(screen.getByLabelText("音色"), { target: { value: "" } });
		expect(speechStorageMock.writeVoice).toHaveBeenCalledWith(null);
	});

	it("persists the completion notification preference", async () => {
		vi.stubGlobal("Notification", { permission: "granted" });
		render(<ControlSettingsView />);

		const toggle = await screen.findByRole("switch");
		expect(toggle).toHaveAttribute("aria-checked", "false");
		fireEvent.click(toggle);

		expect(window.localStorage.getItem("lework-notify-enabled")).toBe("true");
	});

	it("requests permission when notifications are first enabled", async () => {
		const requestPermission = vi.fn().mockResolvedValue("granted");
		vi.stubGlobal("Notification", { permission: "default", requestPermission });
		render(<ControlSettingsView />);

		fireEvent.click(await screen.findByRole("switch"));

		await waitFor(() => expect(requestPermission).toHaveBeenCalledTimes(1));
		expect(window.localStorage.getItem("lework-notify-enabled")).toBe("true");
	});

	it("hides the notification section without browser support", () => {
		render(<ControlSettingsView />);
		expect(screen.queryByRole("switch")).toBeNull();
	});

	it("changes the password and clears the form", async () => {
		render(<ControlSettingsView />);

		fireEvent.change(await screen.findByLabelText("当前密码"), { target: { value: "old-pass" } });
		fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "new-pass-1" } });
		fireEvent.change(screen.getByLabelText("确认新密码"), { target: { value: "new-pass-1" } });
		fireEvent.click(screen.getByRole("button", { name: "更新密码" }));

		await waitFor(() => expect(changePasswordMock).toHaveBeenCalledWith("old-pass", "new-pass-1"));
		expect(await screen.findByText("密码已更新，其他设备需要重新登录。")).toBeTruthy();
		expect(screen.getByLabelText("当前密码")).toHaveValue("");
	});

	it("rejects mismatched or short new passwords locally", async () => {
		render(<ControlSettingsView />);

		fireEvent.change(await screen.findByLabelText("当前密码"), { target: { value: "old-pass" } });
		fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "short" } });
		fireEvent.change(screen.getByLabelText("确认新密码"), { target: { value: "short" } });
		fireEvent.click(screen.getByRole("button", { name: "更新密码" }));
		expect(await screen.findByText("新密码至少 8 位。")).toBeTruthy();

		fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "new-pass-1" } });
		fireEvent.change(screen.getByLabelText("确认新密码"), { target: { value: "new-pass-2" } });
		fireEvent.click(screen.getByRole("button", { name: "更新密码" }));
		expect(await screen.findByText("两次输入的新密码不一致。")).toBeTruthy();
		expect(changePasswordMock).not.toHaveBeenCalled();
	});

	it("persists display preferences and applies the font size", async () => {
		render(<ControlSettingsView />);

		fireEvent.click(await screen.findByRole("button", { name: "完整" }));
		expect(JSON.parse(window.localStorage.getItem("lework-display-prefs") ?? "null")).toMatchObject(
			{ processDisplay: "full" },
		);

		fireEvent.click(screen.getByRole("button", { name: "大" }));
		await waitFor(() => expect(document.documentElement.style.fontSize).toBe("18px"));
	});

	it("shows the account, address and desktop edit action", async () => {
		render(<ControlSettingsView editableAddress />);
		expect(await screen.findByText("admin@example.com")).toBeTruthy();
		expect(screen.getByText("https://cp.example.com/v1")).toBeTruthy();
		expect(screen.getByText("修改服务地址")).toBeTruthy();
	});

	it("离线时提示账号信息不可用而不是未登录", async () => {
		cacheMock.status = { offline: true, lastSyncedAt: 1 };
		meMock.mockRejectedValue(new TypeError("Failed to fetch"));
		render(<ControlSettingsView />);

		expect(await screen.findByText("离线（账号信息不可用）")).toBeTruthy();
		expect(screen.getByText("当前离线")).toBeTruthy();
	});

	it("clears desktop local node identity on logout", async () => {
		const clearLocalNode = vi.fn().mockResolvedValue(undefined);
		installBridge({ clearLocalNode });
		const onReload = vi.fn();
		render(<ControlSettingsView onReload={onReload} />);

		fireEvent.click(await screen.findByRole("button", { name: "退出登录" }));

		await waitFor(() => expect(clearLocalNode).toHaveBeenCalledTimes(1));
		expect(onReload).toHaveBeenCalledTimes(1);
	});

	it("hides manual update check in web builds", () => {
		render(<ControlSettingsView />);
		expect(screen.queryByText("检查更新")).toBeNull();
	});

	it("shows the version and checks for updates", async () => {
		const bridge = installBridge();
		render(<ControlSettingsView />);
		expect(await screen.findByText("v1.2.3")).toBeTruthy();

		fireEvent.click(screen.getByRole("button", { name: "检查更新" }));

		await waitFor(() => expect(bridge.checkForUpdates).toHaveBeenCalledTimes(1));
		expect(await screen.findByText("当前已是最新版本")).toBeTruthy();
	});

	it("disables checking when canCheck is false", async () => {
		installBridge({ getState: vi.fn().mockResolvedValue({ ...idleState, canCheck: false }) });
		render(<ControlSettingsView />);

		expect(await screen.findByText("v1.2.3")).toBeTruthy();
		expect((screen.getByRole("button", { name: "检查更新" }) as HTMLButtonElement).disabled).toBe(
			true,
		);
	});

	it("hides the update section for private deployments", async () => {
		storeMock.isPrivateDeployment = true;
		installBridge();
		render(<ControlSettingsView />);

		expect(await screen.findByText("admin@example.com")).toBeTruthy();
		expect(screen.queryByText("检查更新")).toBeNull();
	});

	it("degrades when getState rejects", async () => {
		installBridge({ getState: vi.fn().mockRejectedValue(new Error("boom")) });
		render(<ControlSettingsView />);

		expect(await screen.findByText("读取更新状态失败，请手动检查")).toBeTruthy();
		expect((screen.getByRole("button", { name: "检查更新" }) as HTMLButtonElement).disabled).toBe(
			false,
		);
	});

	it("opens the download url when an update is available", async () => {
		const bridge = installBridge({
			getState: vi.fn().mockResolvedValue({
				...idleState,
				phase: "available",
				downloadUrl: "https://example.com/lework.deb",
			}),
		});
		render(<ControlSettingsView />);

		expect(await screen.findByText("v1.2.3")).toBeTruthy();
		fireEvent.click(screen.getByRole("button", { name: "下载安装包" }));

		await waitFor(() =>
			expect(bridge.openExternal).toHaveBeenCalledWith("https://example.com/lework.deb"),
		);
	});

	it("restarts into the downloaded update", async () => {
		const bridge = installBridge({
			getState: vi.fn().mockResolvedValue({ ...idleState, phase: "downloaded", canRestart: true }),
		});
		render(<ControlSettingsView />);

		expect(await screen.findByText("v1.2.3")).toBeTruthy();
		fireEvent.click(screen.getByRole("button", { name: "重启并安装" }));

		await waitFor(() => expect(bridge.quitAndInstall).toHaveBeenCalledTimes(1));
	});

	it("omits the download action when available has no downloadUrl", async () => {
		installBridge({ getState: vi.fn().mockResolvedValue({ ...idleState, phase: "available" }) });
		render(<ControlSettingsView />);

		expect(await screen.findByText("v1.2.3")).toBeTruthy();
		expect(screen.queryByText("下载安装包")).toBeNull();
	});
});
