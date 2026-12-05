import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const { setLeftRailCollapsed } = vi.hoisted(() => ({ setLeftRailCollapsed: vi.fn() }));
let collapsed = true;

vi.mock("@lework/store", () => ({
	LEFT_RAIL_MAX_WIDTH: 400,
	LEFT_RAIL_MIN_WIDTH: 280,
	useLayoutStore: (selector: (state: Record<string, unknown>) => unknown) =>
		selector({
			leftRailCollapsed: collapsed,
			leftRailWidth: 320,
			setLeftRailCollapsed,
			setLeftRailWidth: vi.fn(),
		}),
}));

vi.mock("../private-deployment/useBrandIdentity", () => ({
	useBrandIdentity: () => ({ logo: null, name: "Lework" }),
}));

import { Shell } from "./Shell";

afterEach(() => {
	cleanup();
	setLeftRailCollapsed.mockReset();
	collapsed = true;
});

describe("Shell", () => {
	it("renders a visible reopen control when the sidebar is collapsed", () => {
		render(<Shell>内容</Shell>);

		fireEvent.click(screen.getByRole("button", { name: "展开侧栏" }));

		expect(setLeftRailCollapsed).toHaveBeenCalledWith(false);
	});

	it("toggles the sidebar with Ctrl+B", () => {
		render(<Shell>内容</Shell>);

		fireEvent.keyDown(window, { key: "b", ctrlKey: true });

		expect(setLeftRailCollapsed).toHaveBeenCalledWith(false);
	});
});
