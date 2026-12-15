import "@testing-library/jest-dom/vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const { goToRoute, setLeftRailWidth } = vi.hoisted(() => ({
	goToRoute: vi.fn(),
	setLeftRailWidth: vi.fn(),
}));

vi.mock("@lework/store", () => ({
	LEFT_RAIL_DEFAULT_WIDTH: 320,
	LEFT_RAIL_MAX_WIDTH: 360,
	LEFT_RAIL_MIN_WIDTH: 220,
	useLayoutStore: (selector: (state: Record<string, unknown>) => unknown) =>
		selector({
			leftRailCollapsed: false,
			leftRailWidth: 240,
			setLeftRailCollapsed: vi.fn(),
			setLeftRailWidth,
		}),
}));

vi.mock("../private-deployment/useBrandIdentity", () => ({
	useBrandIdentity: () => ({ logo: null, name: "Lework" }),
}));

import { LeftRail } from "./LeftRail";

afterEach(() => {
	cleanup();
	goToRoute.mockReset();
});

function renderRail(currentPath = "/chat") {
	return render(<LeftRail navigation={{ currentPath, goToRoute }} />);
}

describe("LeftRail", () => {
	it("默认只显示主要入口，其余入口收在可展开分组里", () => {
		renderRail();

		for (const label of ["新任务", "项目", "使用量", "设置"]) {
			expect(screen.getByText(label)).toBeInTheDocument();
		}
		for (const label of ["会话", "定时任务", "我的电脑", "待处理"]) {
			expect(screen.queryByText(label)).not.toBeInTheDocument();
		}
	});

	it("点击展开后按顺序显示次级入口，点击分组不导航", () => {
		renderRail();

		fireEvent.click(screen.getByRole("button", { name: "展开" }));

		expect(goToRoute).not.toHaveBeenCalled();
		expect(screen.getByRole("button", { name: "收起" })).toHaveAttribute("aria-expanded", "true");
		const labels = screen
			.getAllByRole("button")
			.map((button) => button.textContent?.trim() ?? "")
			.filter((label) =>
				["新任务", "项目", "使用量", "会话", "定时任务", "我的电脑", "待处理"].includes(label),
			);

		expect(labels).toEqual(["新任务", "项目", "使用量", "会话", "定时任务", "我的电脑", "待处理"]);
	});

	it("当前路由属于次级入口时自动展开", () => {
		renderRail("/pending");

		expect(screen.getByText("待处理")).toBeInTheDocument();
		expect(screen.getByText("待处理").closest("button")).toHaveAttribute("aria-current", "page");
	});

	it("展开后点击次级入口仍会导航", () => {
		renderRail();

		fireEvent.click(screen.getByRole("button", { name: "展开" }));
		fireEvent.click(screen.getByText("会话"));

		expect(goToRoute).toHaveBeenCalledWith("console");
	});

	it("keeps model management inside the nodes entry", () => {
		renderRail();

		expect(screen.queryByText("模型管理")).not.toBeInTheDocument();
	});

	it("控制台路径只高亮会话入口", () => {
		renderRail("/workspaces/console");

		expect(screen.getByText("会话").closest("button")).toHaveAttribute("aria-current", "page");
		expect(screen.getByText("项目").closest("button")).not.toHaveAttribute("aria-current");
	});

	it("navigates to workspaces from the project entry", () => {
		renderRail();

		fireEvent.click(screen.getByText("项目"));

		expect(goToRoute).toHaveBeenCalledWith("workspaces");
	});

	it("keeps the project entry highlighted inside a workspace path", () => {
		renderRail("/workspaces/p1");

		expect(screen.getByText("项目").closest("button")).toHaveAttribute("aria-current", "page");
	});

	it("does not render the old enterprise entries", () => {
		renderRail();

		for (const label of ["工作台", "插件", "自动化"]) {
			expect(screen.queryByText(label)).not.toBeInTheDocument();
		}
	});

	it("exposes a slot below the navigation for page lists", () => {
		const slotRef = vi.fn();
		render(
			<LeftRail navigation={{ currentPath: "/workspaces/console", goToRoute }} slotRef={slotRef} />,
		);

		expect(slotRef).toHaveBeenCalledWith(expect.any(HTMLElement));
	});

	it("双击拖拽手柄恢复默认宽度", () => {
		renderRail();

		fireEvent.doubleClick(screen.getByRole("separator", { name: "调整侧边栏宽度" }));

		expect(setLeftRailWidth).toHaveBeenCalledWith(320);
	});
});
