import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { SidebarSlotProvider, useSidebarSlot } from "./sidebar-slot";

function Probe() {
	const slot = useSidebarSlot();
	return <span>{`${slot.available ? "yes" : "no"}:${slot.element?.id ?? "none"}`}</span>;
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
});
