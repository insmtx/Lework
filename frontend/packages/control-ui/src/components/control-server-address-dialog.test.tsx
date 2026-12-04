// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const storeMocks = vi.hoisted(() => ({
	clearServerBaseURL: vi.fn(),
	readServerAddress: vi.fn(),
	testServerConnection: vi.fn(),
	saveServerBaseURL: vi.fn(),
}));

vi.mock("@lework/store", () => storeMocks);

import { ControlServerAddressDialog } from "./control-server-address-dialog";

const reload = vi.fn();

describe("ControlServerAddressDialog", () => {
	let container: HTMLDivElement;
	let root: Root;

	beforeEach(() => {
		vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
		vi.stubGlobal("location", { reload });
		reload.mockClear();
		storeMocks.clearServerBaseURL.mockReset();
		storeMocks.readServerAddress.mockReset();
		storeMocks.readServerAddress.mockResolvedValue(null);
		storeMocks.testServerConnection.mockReset();
		storeMocks.saveServerBaseURL.mockReset();
		container = document.createElement("div");
		document.body.appendChild(container);
		root = createRoot(container);
	});

	afterEach(() => {
		act(() => root.unmount());
		container.remove();
		delete (window as Window & { leworkDesktop?: unknown }).leworkDesktop;
		vi.unstubAllGlobals();
	});

	async function openDialog(onOpenChange: (open: boolean) => void, onSaved?: () => void) {
		await act(async () => {
			root.render(
				<ControlServerAddressDialog open onOpenChange={onOpenChange} onSaved={onSaved} />,
			);
		});
	}

	async function submit(address: string) {
		const input = document.querySelector<HTMLInputElement>("#control-server-address");
		if (!input) throw new Error("address input was not rendered");
		const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
		setter?.call(input, address);
		input.dispatchEvent(new Event("input", { bubbles: true }));

		const form = document.querySelector("form");
		if (!form) throw new Error("dialog form was not rendered");
		await act(async () => {
			form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
		});
	}

	it("测试通过后保存、关闭并回调 onSaved", async () => {
		storeMocks.testServerConnection.mockResolvedValue("https://cp.example.com/v1");
		const onOpenChange = vi.fn();
		const onSaved = vi.fn();
		await openDialog(onOpenChange, onSaved);

		await submit("https://cp.example.com");

		expect(storeMocks.testServerConnection).toHaveBeenCalledWith("https://cp.example.com");
		expect(storeMocks.saveServerBaseURL).toHaveBeenCalledWith("https://cp.example.com/v1");
		expect(storeMocks.clearServerBaseURL).not.toHaveBeenCalled();
		expect(onOpenChange).toHaveBeenCalledWith(false);
		expect(onSaved).toHaveBeenCalledTimes(1);
		expect(reload).not.toHaveBeenCalled();
	});

	it("没有 onSaved 时整页重新加载", async () => {
		storeMocks.testServerConnection.mockResolvedValue("https://cp.example.com/v1");
		const onOpenChange = vi.fn();
		await openDialog(onOpenChange);

		await submit("https://cp.example.com");

		expect(onOpenChange).toHaveBeenCalledWith(false);
		expect(reload).toHaveBeenCalledTimes(1);
	});

	it("连接失败时展示 store 的中文错误并保持打开", async () => {
		storeMocks.testServerConnection.mockRejectedValue(new Error("连接超时，请检查服务地址和网络"));
		const onOpenChange = vi.fn();
		const onSaved = vi.fn();
		await openDialog(onOpenChange, onSaved);

		await submit("https://broken.example.com");

		expect(document.body.textContent).toContain("连接超时，请检查服务地址和网络");
		expect(storeMocks.saveServerBaseURL).not.toHaveBeenCalled();
		expect(onOpenChange).not.toHaveBeenCalled();
		expect(onSaved).not.toHaveBeenCalled();
		expect(reload).not.toHaveBeenCalled();
	});

	it("展示当前实际生效的服务地址", async () => {
		storeMocks.readServerAddress.mockResolvedValue("http://127.0.0.1:8787");
		await openDialog(vi.fn());

		expect(document.body.textContent).toContain("当前地址：http://127.0.0.1:8787");
	});

	it("测试失败后允许仍然保存，避免改不了地址", async () => {
		storeMocks.testServerConnection.mockRejectedValue(new Error("连接超时，请检查服务地址和网络"));
		const onOpenChange = vi.fn();
		const onSaved = vi.fn();
		await openDialog(onOpenChange, onSaved);

		await submit("http://le.ckeyer.com");
		expect(storeMocks.saveServerBaseURL).not.toHaveBeenCalled();

		const button = [...document.querySelectorAll("button")].find((item) =>
			item.textContent?.includes("仍然保存"),
		);
		expect(button).toBeTruthy();
		await act(async () => {
			button?.click();
		});

		expect(storeMocks.saveServerBaseURL).toHaveBeenCalledWith("http://le.ckeyer.com");
		expect(onOpenChange).toHaveBeenCalledWith(false);
		expect(onSaved).toHaveBeenCalledTimes(1);
	});

	it("重新打开时清空上次的地址与错误", async () => {
		storeMocks.testServerConnection.mockRejectedValue(new Error("服务返回异常状态（HTTP 502）"));
		const onOpenChange = vi.fn();
		await openDialog(onOpenChange);

		await submit("https://broken.example.com");
		expect(document.body.textContent).toContain("服务返回异常状态（HTTP 502）");

		await act(async () => {
			root.render(<ControlServerAddressDialog open={false} onOpenChange={onOpenChange} />);
		});
		await openDialog(onOpenChange);

		const input = document.querySelector<HTMLInputElement>("#control-server-address");
		expect(input?.value).toBe("");
		expect(document.body.textContent).not.toContain("服务返回异常状态（HTTP 502）");
	});

	it("shows the local backend button only when the bridge reports availability", async () => {
		(window as Window & { leworkDesktop?: unknown }).leworkDesktop = {
			isLocalBackendAvailable: async () => true,
			useLocalBackend: vi.fn(),
		};
		await openDialog(vi.fn());
		expect(document.body.textContent).toContain("使用本机内置服务");

		delete (window as Window & { leworkDesktop?: unknown }).leworkDesktop;
		await openDialog(vi.fn());
		expect(document.body.textContent).not.toContain("使用本机内置服务");
	});

	it("uses the local backend, clears the stored address and calls onSaved", async () => {
		const useLocalBackend = vi.fn().mockResolvedValue(undefined);
		(window as Window & { leworkDesktop?: unknown }).leworkDesktop = {
			isLocalBackendAvailable: async () => true,
			useLocalBackend,
		};
		const onOpenChange = vi.fn();
		const onSaved = vi.fn();
		await openDialog(onOpenChange, onSaved);

		const button = [...document.querySelectorAll("button")].find((item) =>
			item.textContent?.includes("使用本机内置服务"),
		);
		await act(async () => {
			button?.click();
		});

		expect(useLocalBackend).toHaveBeenCalledTimes(1);
		expect(storeMocks.clearServerBaseURL).toHaveBeenCalledTimes(1);
		// 必须先清地址再回调：onSaved 里的 reload 会读取 localStorage 并上报地址。
		const clearOrder = storeMocks.clearServerBaseURL.mock.invocationCallOrder[0] ?? Number.NaN;
		const savedOrder = onSaved.mock.invocationCallOrder[0] ?? Number.NaN;
		expect(clearOrder).toBeLessThan(savedOrder);
		expect(onOpenChange).toHaveBeenCalledWith(false);
		expect(onSaved).toHaveBeenCalledTimes(1);
		expect(reload).not.toHaveBeenCalled();
	});

	it("keeps the dialog open and shows the error when the local backend fails", async () => {
		(window as Window & { leworkDesktop?: unknown }).leworkDesktop = {
			isLocalBackendAvailable: async () => true,
			useLocalBackend: vi.fn().mockRejectedValue(new Error("端口被占用，无法启动本机服务")),
		};
		const onOpenChange = vi.fn();
		const onSaved = vi.fn();
		await openDialog(onOpenChange, onSaved);

		const button = [...document.querySelectorAll("button")].find((item) =>
			item.textContent?.includes("使用本机内置服务"),
		);
		await act(async () => {
			button?.click();
		});

		expect(document.body.textContent).toContain("端口被占用，无法启动本机服务");
		expect(storeMocks.saveServerBaseURL).not.toHaveBeenCalled();
		expect(storeMocks.clearServerBaseURL).not.toHaveBeenCalled();
		expect(onOpenChange).not.toHaveBeenCalled();
		expect(onSaved).not.toHaveBeenCalled();
		expect(reload).not.toHaveBeenCalled();
	});
});
