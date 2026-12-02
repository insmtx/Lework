import { describe, expect, it } from "vitest";
import { createConsoleNavigation } from "./navigation";

describe("createConsoleNavigation", () => {
	it("maps every navigation route to the web path", () => {
		const pushed: string[] = [];
		const nav = createConsoleNavigation({ pathname: "/chat", push: (p) => pushed.push(p) });

		nav.goToRoute("chat");
		nav.goToRoute("workspaces");
		nav.goToRoute("schedules");
		nav.goToRoute("nodes");
		nav.goToRoute("pending");
		nav.goToRoute("settings");
		nav.goToPath?.("/x");

		expect(pushed).toEqual([
			"/chat",
			"/workspaces",
			"/schedules",
			"/nodes",
			"/pending",
			"/settings",
			"/x",
		]);
	});

	it("keeps the host path as currentPath", () => {
		const nav = createConsoleNavigation({ pathname: "/workspaces/p1", push: () => undefined });

		expect(nav.currentPath).toBe("/workspaces/p1");
	});
});
