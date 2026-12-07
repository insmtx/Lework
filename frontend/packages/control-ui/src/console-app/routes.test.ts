import { describe, expect, it } from "vitest";
import { consoleRoutes, consoleSessionPath, workspaceFilesPath, workspacePath } from "./routes";

describe("consoleRoutes", () => {
	it("keeps every navigation entry mapped to one route", () => {
		expect(Object.keys(consoleRoutes).sort()).toEqual([
			"chat",
			"models",
			"nodes",
			"pending",
			"schedules",
			"settings",
			"workspaces",
			"workspacesConsole",
		]);
	});

	it("encodes dynamic segments and keeps the console deep link stable", () => {
		expect(workspacePath("x/y")).toBe("/workspaces/x%2Fy");
		expect(workspaceFilesPath("x/y")).toBe("/workspaces/x%2Fy/files");
		expect(consoleSessionPath("n", "s")).toBe("/workspaces/console?node=n&session=s");
		expect(consoleRoutes.workspacesConsole).toBe("/workspaces/console");
	});
});
