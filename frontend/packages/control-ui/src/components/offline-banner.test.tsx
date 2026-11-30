// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { OfflineBanner } from "./offline-banner";

it("展示数据截止时间并可重试", async () => {
	const reload = vi.fn();
	vi.stubGlobal("location", { reload });
	const container = document.createElement("div");
	const root = createRoot(container);
	await act(async () => {
		root.render(<OfflineBanner lastSyncedAt={Date.UTC(2026, 10, 30, 4, 5)} />);
	});
	expect(container.textContent).toContain("离线");
	expect(container.textContent).toContain("数据截止");
	const button = [...container.querySelectorAll("button")].find((item) =>
		item.textContent?.includes("重试"),
	);
	await act(async () => button?.click());
	expect(reload).toHaveBeenCalled();
	vi.unstubAllGlobals();
});
