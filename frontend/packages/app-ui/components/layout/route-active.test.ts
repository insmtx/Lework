import { describe, expect, it } from "vitest";

import { isRouteActive } from "./route-active";

describe("isRouteActive", () => {
	it("把根路径视为新任务", () => {
		expect(isRouteActive("/", "chat")).toBe(true);
	});

	it("命中入口自身路径与子路由", () => {
		expect(isRouteActive("/chat", "chat")).toBe(true);
		expect(isRouteActive("/chat/abc", "chat")).toBe(true);
		expect(isRouteActive("/nodes", "nodes")).toBe(true);
		expect(isRouteActive("/workspaces", "workspaces")).toBe(true);
		expect(isRouteActive("/workspaces/p1", "workspaces")).toBe(true);
	});

	it("控制台只激活会话入口", () => {
		expect(isRouteActive("/workspaces/console", "console")).toBe(true);
		expect(isRouteActive("/workspaces/console", "workspaces")).toBe(false);
	});

	it("不把相邻入口算成当前入口", () => {
		expect(isRouteActive("/nodes", "chat")).toBe(false);
		expect(isRouteActive("/workspaces-other", "workspaces")).toBe(false);
	});

	it("没有路径时不命中", () => {
		expect(isRouteActive(undefined, "settings")).toBe(false);
	});
});
