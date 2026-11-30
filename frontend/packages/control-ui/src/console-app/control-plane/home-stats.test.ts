import { describe, expect, it } from "vitest";

import type { NodeView, OverviewNode, ProjectSummary } from "../../types";
import { homeStats } from "./home-stats";

describe("homeStats", () => {
	it("汇总节点、项目、待处理与运行中", () => {
		const nodes = [
			{ id: "n1", connected: true },
			{ id: "n2", connected: false },
		] as NodeView[];
		const projects = [{ key: "p1" }, { key: "p2" }, { key: "p3" }] as ProjectSummary[];
		const overview: OverviewNode[] = [
			{
				node_id: "n1",
				name: "n1",
				connected: true,
				sessions: [
					{
						session_id: "s1",
						state: "running",
						pending_permissions: 1,
						pending_forms: 1,
						last_activity: "",
					},
					{
						session_id: "s2",
						state: "running",
						pending_permissions: 0,
						pending_forms: 1,
						last_activity: "",
					},
					{
						session_id: "s3",
						state: "waiting_permission",
						pending_permissions: 0,
						pending_forms: 0,
						last_activity: "",
					},
				],
			},
		];

		expect(homeStats(nodes, projects, overview)).toEqual({
			online: 1,
			totalNodes: 2,
			projects: 3,
			pending: 3,
			running: 2,
		});
	});

	it("空输入返回全 0", () => {
		expect(homeStats([], [], [])).toEqual({
			online: 0,
			totalNodes: 0,
			projects: 0,
			pending: 0,
			running: 0,
		});
	});
});
