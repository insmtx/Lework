// @vitest-environment jsdom
import { SidebarSlotProvider } from "@lework/app-ui/sidebar-slot";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SidebarToggleButton } from "./sidebar-toggle-button";

afterEach(cleanup);

describe("SidebarToggleButton", () => {
	it("展开态提供收起入口", () => {
		const toggle = vi.fn();
		render(
			<SidebarSlotProvider element={null} collapsed={false} toggle={toggle}>
				<SidebarToggleButton />
			</SidebarSlotProvider>,
		);

		fireEvent.click(screen.getByRole("button", { name: "收起侧栏" }));

		expect(toggle).toHaveBeenCalledOnce();
	});

	it("收起态提供展开入口", () => {
		const toggle = vi.fn();
		render(
			<SidebarSlotProvider element={null} collapsed toggle={toggle}>
				<SidebarToggleButton />
			</SidebarSlotProvider>,
		);

		fireEvent.click(screen.getByRole("button", { name: "展开侧栏" }));

		expect(toggle).toHaveBeenCalledOnce();
	});

	it("没有 Shell 宿主时不渲染", () => {
		render(<SidebarToggleButton />);
		expect(screen.queryByRole("button")).toBeNull();
	});
});
