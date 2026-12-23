import { describe, expect, it } from "vitest";
import type { ProjectSummary, Session } from "../types";
import {
	findProjectForSession,
	isPathPrefix,
	nodeCanCreateSession,
	projectDirectoryOnNode,
	projectDisplayName,
	projectNameError,
	projectsOnNode,
	resolveDefaultProject,
	sessionKey,
	sessionMatchesProject,
	sortSessionsByActivity,
} from "./model";

function project(overrides: Partial<ProjectSummary> = {}): ProjectSummary {
	return {
		key: "proj-a",
		id: "proj-a",
		canonical: "/work/a",
		nodes: [{ node_id: "node-1", online: true, last_seen: "" }],
		last_seen: "2026-11-30T00:00:00Z",
		...overrides,
	};
}

function session(overrides: Partial<Session> = {}): Session {
	return {
		id: "s1",
		directory: "/work/a",
		projectID: "proj-a",
		updatedAt: "2026-11-30T00:00:00Z",
		...overrides,
	};
}

describe("projects/model", () => {
	it("别名优先，否则取 canonical 末段", () => {
		expect(projectDisplayName({ canonical: "/work/demo", alias: " 演示 " })).toBe("演示");
		expect(projectDisplayName({ canonical: "/work/demo/" })).toBe("demo");
		expect(projectDisplayName({ canonical: "C:\\Users\\me\\demo" })).toBe("demo");
		expect(projectDisplayName({ canonical: "C:\\Users\\me\\demo\\" })).toBe("demo");
	});

	it("按 / 分段判断前缀，不把 /w/rep 当成 /w/repo", () => {
		expect(isPathPrefix("/w/repo", "/w/repo/src")).toBe(true);
		expect(isPathPrefix("/w/repo", "/w/repo")).toBe(true);
		expect(isPathPrefix("/w/rep", "/w/repo")).toBe(false);
		expect(isPathPrefix("C:\\work\\repo", "c:\\work\\repo\\src")).toBe(true);
		expect(isPathPrefix("C:\\work\\repo", "C:\\work\\rep")).toBe(false);
	});

	it("不同节点使用各自的 canonical", () => {
		const p = project({
			nodes: [
				{ node_id: "node-1", online: true, last_seen: "", canonical: "/box/a" },
				{ node_id: "node-2", online: true, last_seen: "", canonical: "/other/a" },
			],
		});
		expect(projectDirectoryOnNode(p, "node-1")).toBe("/box/a");
		expect(projectDirectoryOnNode(p, "missing")).toBe("/work/a");
	});

	it("global 项目用目录归属，普通项目用 projectID", () => {
		expect(sessionMatchesProject(session(), "proj-a", "/work/a")).toBe(true);
		expect(sessionMatchesProject(session({ projectID: "other" }), "proj-a", "/work/a")).toBe(false);
		const g = session({ projectID: "global", directory: "/work/a/src" });
		expect(sessionMatchesProject(g, "global:/work/a", "/work/a")).toBe(true);
		expect(sessionMatchesProject(g, "global:/work/a", "/work/b")).toBe(false);
	});

	it("项目按会话活动时间倒序，缺失时间排末尾", () => {
		const rows = [
			{ nodeID: "n", session: session({ id: "old", updatedAt: "2026-11-01T00:00:00Z" }) },
			{ nodeID: "n", session: session({ id: "unknown", updatedAt: undefined }) },
			{ nodeID: "n", session: session({ id: "new", updatedAt: "2026-11-30T00:00:00Z" }) },
		];
		expect(sortSessionsByActivity(rows).map((row) => row.session.id)).toEqual([
			"new",
			"old",
			"unknown",
		]);
	});

	it("归档会话稳定排到未归档之后", () => {
		const rows = [
			{ session: { id: "old", updatedAt: "2026-11-01T00:00:00Z" } as Session },
			{ session: { id: "new-archived", updatedAt: "2026-11-30T00:00:00Z" } as Session },
			{ session: { id: "new-active", updatedAt: "2026-11-29T00:00:00Z" } as Session },
		];
		const sorted = sortSessionsByActivity(rows, (row) => row.session.id === "new-archived");
		expect(sorted.map((row) => row.session.id)).toEqual(["new-active", "old", "new-archived"]);
	});

	it("解析目录所在的最深项目；没有则返回 null", () => {
		const outer = project({ key: "outer", id: "outer", canonical: "/work" });
		const inner = project({ key: "inner", id: "inner", canonical: "/work/repo" });
		expect(resolveDefaultProject([outer, inner], "node-1", "/work/repo/src")?.key).toBe("inner");
		expect(resolveDefaultProject([outer, inner], "node-1", "/elsewhere")).toBeNull();
	});

	it("findProjectForSession 选最深匹配", () => {
		const outer = project({ key: "outer", canonical: "/work" });
		const inner = project({ key: "inner", canonical: "/work/repo" });
		expect(
			findProjectForSession(session({ directory: "/work/repo/src", projectID: "inner" }), [
				outer,
				inner,
			])?.key,
		).toBe("inner");
	});

	it("projectID 未命中任何项目时按最深目录兜底", () => {
		const outer = project({ key: "outer", canonical: "/work" });
		const inner = project({ key: "inner", canonical: "/work/repo" });
		expect(
			findProjectForSession(
				session({ directory: "/work/repo/src", projectID: "stale-id" }),
				[outer, inner],
				"node-1",
			)?.key,
		).toBe("inner");
	});

	it("project_key 命中时直接归到该卡，即使 projectID 指向别名", () => {
		const card = project({ key: "new", canonical: "/work/repo" });
		const alias = project({ key: "old", canonical: "/work/repo" });
		expect(
			findProjectForSession(
				session({ directory: "/work/repo", projectID: "old", project_key: "new" }),
				[alias, card],
				"node-1",
			)?.key,
		).toBe("new");
	});

	it("project_key 指向不存在的卡时退回目录兜底", () => {
		const outer = project({ key: "outer", canonical: "/work" });
		const inner = project({ key: "inner", canonical: "/work/repo" });
		expect(
			findProjectForSession(
				session({ directory: "/work/repo/src", projectID: "stale-id", project_key: "gone" }),
				[outer, inner],
				"node-1",
			)?.key,
		).toBe("inner");
	});

	it("project_key 与卡片一致时直接匹配", () => {
		const s = session({ projectID: "old", project_key: "new" });
		expect(sessionMatchesProject(s, "new", "/work/repo")).toBe(true);
	});

	it("兜底只看会话所在节点的项目", () => {
		const remote = project({
			key: "remote",
			canonical: "/work/a",
			nodes: [{ node_id: "node-2", online: true, last_seen: "" }],
		});
		expect(
			findProjectForSession(
				session({ directory: "/work/a", projectID: "stale-id" }),
				[remote],
				"node-1",
			),
		).toBeNull();
	});

	it("离线或缺能力时不能新建", () => {
		expect(nodeCanCreateSession({ connected: false })).toBe(false);
		expect(nodeCanCreateSession({ connected: true })).toBe(true);
		expect(nodeCanCreateSession({ connected: true, capabilities: ["session.create"] })).toBe(true);
		expect(nodeCanCreateSession({ connected: true, capabilities: ["session.show"] })).toBe(false);
	});

	it("项目名校验拒绝路径分隔符与控制字符", () => {
		expect(projectNameError("demo")).toBeNull();
		expect(projectNameError("a/b")).not.toBeNull();
		expect(projectNameError("..")).not.toBeNull();
		expect(projectNameError(".")).not.toBeNull();
		expect(projectNameError(".hidden")).not.toBeNull();
		expect(projectNameError("x".repeat(65))).not.toBeNull();
	});

	it("projectsOnNode 只保留出现在该节点的项目", () => {
		const onNode = project({
			key: "on",
			nodes: [{ node_id: "node-1", online: true, last_seen: "" }],
		});
		const offNode = project({
			key: "off",
			nodes: [{ node_id: "node-2", online: true, last_seen: "" }],
		});
		expect(projectsOnNode([onNode, offNode], "node-1").map((p) => p.key)).toEqual(["on"]);
	});

	it("sessionKey 区分节点", () => {
		expect(sessionKey("n1", "s1")).not.toBe(sessionKey("n2", "s1"));
	});
});
