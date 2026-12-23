// @vitest-environment jsdom

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DesktopModeGate, DesktopModePicker } from "../components/desktop-mode-picker";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("desktop mode picker", () => {
	let container: HTMLDivElement;
	let root: Root;

	beforeEach(() => {
		container = document.createElement("div");
		document.body.appendChild(container);
		root = createRoot(container);
	});

	afterEach(() => {
		act(() => root.unmount());
		container.remove();
		delete (window as unknown as { leworkDesktop?: unknown }).leworkDesktop;
	});

	it("disables standalone mode on macOS and explains remote-only support", async () => {
		const onSelect = vi.fn();
		await act(async () => {
			root.render(
				<DesktopModePicker
					localAvailable={false}
					platform="darwin"
					busy={false}
					onSelect={onSelect}
				/>,
			);
		});
		expect(container.textContent).toContain("macOS 暂不支持单机模式，请使用连接服务器模式");
		const buttons = [...container.querySelectorAll("button")];
		const localButton = buttons.find((button) => button.textContent?.includes("使用单机模式"));
		expect(localButton?.disabled).toBe(true);
		const remoteButton = buttons.find((button) => button.textContent?.includes("连接服务器"));
		act(() => remoteButton?.click());
		expect(onSelect).toHaveBeenCalledWith("remote");
	});

	it("selects local mode when available", async () => {
		const onSelect = vi.fn();
		await act(async () => {
			root.render(
				<DesktopModePicker
					localAvailable={true}
					platform="linux"
					busy={false}
					onSelect={onSelect}
				/>,
			);
		});
		const localButton = [...container.querySelectorAll("button")].find((button) =>
			button.textContent?.includes("使用单机模式"),
		);
		expect(localButton?.disabled).toBe(false);
		act(() => localButton?.click());
		expect(onSelect).toHaveBeenCalledWith("local");
	});

	it("shows the picker instead of children when the mode is unconfigured", async () => {
		(window as unknown as { leworkDesktop?: unknown }).leworkDesktop = {
			getMode: vi.fn().mockResolvedValue({
				mode: "unconfigured",
				localAvailable: true,
				platform: "win32",
			}),
		};
		await act(async () => {
			root.render(
				<DesktopModeGate>
					<div>console-shell</div>
				</DesktopModeGate>,
			);
		});
		expect(container.textContent).toContain("选择 Lework 使用方式");
		expect(container.textContent).not.toContain("console-shell");
	});

	it("renders children when mode is configured or bridge is absent", async () => {
		(window as unknown as { leworkDesktop?: unknown }).leworkDesktop = {
			getMode: vi.fn().mockResolvedValue({
				mode: "remote",
				localAvailable: true,
				platform: "linux",
			}),
		};
		await act(async () => {
			root.render(
				<DesktopModeGate>
					<div>console-shell</div>
				</DesktopModeGate>,
			);
		});
		expect(container.textContent).toContain("console-shell");
	});
});
