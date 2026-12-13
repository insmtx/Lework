import { describe, expect, it } from "vitest";
import {
	consoleRoutes,
	consoleSessionPath,
	nodeModelsPath,
	workspaceFilesPath,
	workspacePath,
} from "./routes";

describe("consoleRoutes", () => {
	it("keeps every navigation entry mapped to one route", () => {
		expect(Object.keys(consoleRoutes).sort()).toEqual([
			"chat",
			"nodeModels",
			"nodes",
			"pending",
			"schedules",
			"settings",
			"usage",
			"workspaces",
			"workspacesConsole",
		]);
	});

	it("carries the selected node in the model page query", () => {
		expect(nodeModelsPath("n/1")).toBe("/nodes/models?node=n%2F1");
		expect(consoleRoutes.nodeModels).toBe("/nodes/models");
	});

	it("encodes dynamic segments and keeps the console deep link stable", () => {
		expect(workspacePath("x/y")).toBe("/workspaces/x%2Fy");
		expect(workspaceFilesPath("x/y")).toBe("/workspaces/x%2Fy/files");
		expect(consoleSessionPath("n", "s")).toBe("/workspaces/console?node=n&session=s");
		expect(consoleRoutes.workspacesConsole).toBe("/workspaces/console");
	});
});
