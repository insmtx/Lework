// @vitest-environment jsdom
import { SidebarSlotProvider } from "@lework/app-ui/sidebar-slot";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SidebarReopenButton } from "./sidebar-reopen-button";

afterEach(cleanup);

describe("SidebarReopenButton", () => {
	it("收起时提供可见的展开入口", () => {
		const expand = vi.fn();
		render(
			<SidebarSlotProvider element={null} collapsed expand={expand}>
				<SidebarReopenButton />
			</SidebarSlotProvider>,
		);

		fireEvent.click(screen.getByRole("button", { name: "展开侧栏" }));

		expect(expand).toHaveBeenCalledOnce();
	});

	it("展开或没有 Shell 宿主时不渲染", () => {
		const { rerender } = render(
			<SidebarSlotProvider element={null} collapsed={false}>
				<SidebarReopenButton />
			</SidebarSlotProvider>,
		);
		expect(screen.queryByRole("button", { name: "展开侧栏" })).toBeNull();

		rerender(<SidebarReopenButton />);
		expect(screen.queryByRole("button", { name: "展开侧栏" })).toBeNull();
	});
});
