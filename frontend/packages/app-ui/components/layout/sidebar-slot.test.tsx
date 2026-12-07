import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SidebarSlotProvider, useSidebarSlot } from "./sidebar-slot";

afterEach(cleanup);

function Probe() {
	const slot = useSidebarSlot();
	return (
		<div>
			<span>{`${slot.available ? "yes" : "no"}:${slot.element?.id ?? "none"}`}</span>
			<button type="button" onClick={slot.toggle}>
				切换侧栏
			</button>
		</div>
	);
}

describe("SidebarSlot", () => {
	it("无宿主时报告不可用", () => {
		render(<Probe />);
		expect(screen.getByText("no:none")).toBeTruthy();
	});

	it("宿主提供挂载点后报告元素", () => {
		const element = document.createElement("div");
		element.id = "slot";
		render(
			<SidebarSlotProvider element={element}>
				<Probe />
			</SidebarSlotProvider>,
		);
		expect(screen.getByText("yes:slot")).toBeTruthy();
	});

	it("toggle 透传给宿主", () => {
		const toggle = vi.fn();
		render(
			<SidebarSlotProvider element={null} toggle={toggle}>
				<Probe />
			</SidebarSlotProvider>,
		);
		fireEvent.click(screen.getByRole("button", { name: "切换侧栏" }));
		expect(toggle).toHaveBeenCalledOnce();
	});
});
