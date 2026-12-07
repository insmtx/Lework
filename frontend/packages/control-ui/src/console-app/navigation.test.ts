import { describe, expect, it } from "vitest";
import { createConsoleNavigation } from "./navigation";

describe("createConsoleNavigation", () => {
	it("maps every navigation route to the web path", () => {
		const pushed: string[] = [];
		const nav = createConsoleNavigation({ pathname: "/chat", push: (p) => pushed.push(p) });

		nav.goToRoute("chat");
		nav.goToRoute("console");
		nav.goToRoute("workspaces");
		nav.goToRoute("schedules");
		nav.goToRoute("nodes");
		nav.goToRoute("models");
		nav.goToRoute("pending");
		nav.goToRoute("settings");
		nav.goToPath?.("/x");

		expect(pushed).toEqual([
			"/chat",
			"/workspaces/console",
			"/workspaces",
			"/schedules",
			"/nodes",
			"/models",
			"/pending",
			"/settings",
			"/x",
		]);
	});

	it("透传 replace 给 replacePath", () => {
		const replaced: string[] = [];
		const nav = createConsoleNavigation({
			pathname: "/workspaces/console",
			push: () => undefined,
			replace: (path) => replaced.push(path),
		});

		nav.replacePath?.("/workspaces/console?node=n1&session=s1");

		expect(replaced).toEqual(["/workspaces/console?node=n1&session=s1"]);
	});

	it("keeps the host path as currentPath", () => {
		const nav = createConsoleNavigation({ pathname: "/workspaces/p1", push: () => undefined });

		expect(nav.currentPath).toBe("/workspaces/p1");
	});
});
