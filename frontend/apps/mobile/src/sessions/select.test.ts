import type { ProjectSummary, Session } from "@lework/api";
import { describe, expect, it } from "vitest";
import {
	nextRecentLimit,
	recentProjectOptions,
	selectNodeSessions,
	selectProjectSessionRefs,
	selectProjectSessions,
	selectSiblingSessions,
	sortSessionsByActivity,
} from "./select";

function session(overrides: Partial<Session> & { id: string }): Session {
	return { ...overrides } as Session;
}

function project(key: string): ProjectSummary {
	return {
		key,
		id: key,
		canonical: `/w/${key}`,
		nodes: [{ node_id: "n1", online: true, last_seen: "2026-11-12T00:00:00Z" }],
		last_seen: "2026-11-12T00:00:00Z",
	} as ProjectSummary;
}

describe("selectProjectSessionRefs", () => {
	it("从跨节点列表挑出该项目的会话，按活动倒序", () => {
		const refs = [
			{
				nodeID: "n1",
				session: session({ id: "old", projectID: "repo", updatedAt: "2026-11-12T00:00:00Z" }),
			},
			{
				nodeID: "n1",
				session: session({ id: "other", projectID: "other", updatedAt: "2026-11-12T00:03:00Z" }),
			},
			{
				nodeID: "n1",
				session: session({ id: "new", projectID: "repo", updatedAt: "2026-11-12T00:02:00Z" }),
			},
		];

		expect(
			selectProjectSessionRefs(refs, project("repo"), [project("repo")]).map(
				(ref) => ref.session.id,
			),
		).toEqual(["new", "old"]);
	});

	it("嵌套项目按最长路径归属，子项目会话不出现在父项目", () => {
		const outer = { ...project("global:/w/repo"), id: "global", canonical: "/w/repo" };
		const inner = {
			...project("global:/w/repo/pkg"),
			id: "global",
			canonical: "/w/repo/pkg",
		};
		const refs = [
			{
				nodeID: "n1",
				session: session({ id: "inner", projectID: "global", directory: "/w/repo/pkg/src" }),
			},
			{
				nodeID: "n1",
				session: session({ id: "outer", projectID: "global", directory: "/w/repo/src" }),
			},
		];

		expect(
			selectProjectSessionRefs(refs, outer, [outer, inner]).map((ref) => ref.session.id),
		).toEqual(["outer"]);
	});

	it("归档会话排在未归档之后", () => {
		const refs = [
			{
				nodeID: "n1",
				session: session({ id: "recent", projectID: "repo", updatedAt: "2026-11-12T00:02:00Z" }),
			},
			{
				nodeID: "n1",
				session: session({ id: "older", projectID: "repo", updatedAt: "2026-11-12T00:00:00Z" }),
			},
		];

		expect(
			selectProjectSessionRefs(
				refs,
				project("repo"),
				[project("repo")],
				(ref) => ref.session.id === "recent",
			).map((ref) => ref.session.id),
		).toEqual(["older", "recent"]);
	});
});

describe("selectNodeSessions", () => {
	it("只保留该节点的会话，保持传入顺序", () => {
		const refs = [
			{ nodeID: "n1", session: session({ id: "s1" }) },
			{ nodeID: "n2", session: session({ id: "s2" }) },
			{ nodeID: "n1", session: session({ id: "s3" }) },
		];
		expect(selectNodeSessions(refs, "n1").map((item) => item.id)).toEqual(["s1", "s3"]);
	});
});

describe("selectProjectSessions", () => {
	it("优先按 projectID 匹配，包含项目子目录里的会话", () => {
		const refs = [
			{ nodeID: "n1", session: session({ id: "s1", projectID: "repo", directory: "/w/repo/sub" }) },
			{ nodeID: "n1", session: session({ id: "s2", projectID: "other" }) },
		];
		const selected = selectProjectSessions(refs, "repo", "/w/repo");
		expect(selected.map((ref) => ref.session.id)).toEqual(["s1"]);
	});

	it("project_key 与服务端卡片一致时纳入，即使 projectID 指向别名", () => {
		const refs = [
			{
				nodeID: "n1",
				session: session({ id: "s1", projectID: "old", project_key: "new", directory: "/w/repo" }),
			},
			{ nodeID: "n1", session: session({ id: "s2", projectID: "other", directory: "/w/other" }) },
		];
		const selected = selectProjectSessions(refs, "new", "/w/repo");
		expect(selected.map((ref) => ref.session.id)).toEqual(["s1"]);
	});

	it("缺少 projectID 时退回 canonical 前缀", () => {
		const refs = [
			{ nodeID: "n1", session: session({ id: "s1", directory: "/w/repo/src" }) },
			{ nodeID: "n1", session: session({ id: "s2", directory: "/w/rep" }) },
		];
		const selected = selectProjectSessions(refs, "repo", "/w/repo");
		expect(selected.map((ref) => ref.session.id)).toEqual(["s1"]);
	});

	it("global 聚合键要求目录也在该项目下", () => {
		const refs = [
			{
				nodeID: "n1",
				session: session({ id: "s1", projectID: "global", directory: "/w/one/x" }),
			},
			{
				nodeID: "n1",
				session: session({ id: "s2", projectID: "global", directory: "/w/two/x" }),
			},
		];
		const selected = selectProjectSessions(refs, "global:/w/one", "/w/one");
		expect(selected.map((ref) => ref.session.id)).toEqual(["s1"]);
	});
});

describe("selectSiblingSessions", () => {
	it("只留同项目会话，按最近活动倒序", () => {
		const sessions = [
			session({ id: "new", projectID: "repo", updatedAt: "2026-11-12T00:00:00Z" }),
			session({ id: "old", projectID: "repo", updatedAt: "2026-11-01T00:00:00Z" }),
			session({ id: "other", projectID: "other" }),
		];

		expect(selectSiblingSessions(sessions, "repo", "/w/repo").map((item) => item.id)).toEqual([
			"new",
			"old",
		]);
	});

	it("global 项目用目录前缀区分兄弟仓库", () => {
		const sessions = [
			session({ id: "one", projectID: "global", directory: "/w/one/x" }),
			session({ id: "two", projectID: "global", directory: "/w/two/x" }),
		];

		expect(
			selectSiblingSessions(sessions, "global:/w/one", "/w/one").map((item) => item.id),
		).toEqual(["one"]);
	});

	it("归档的兄弟会话排在最后", () => {
		const sessions = [
			session({ id: "done", projectID: "repo", updatedAt: "2026-11-12T00:00:00Z" }),
			session({ id: "active", projectID: "repo", updatedAt: "2026-11-01T00:00:00Z" }),
		];

		expect(
			selectSiblingSessions(sessions, "repo", "/w/repo", (item) => item.id === "done").map(
				(item) => item.id,
			),
		).toEqual(["active", "done"]);
	});
});

describe("sortSessionsByActivity", () => {
	it("按更新时间倒序，缺失时间的排在后面", () => {
		const refs = [
			{ nodeID: "n1", session: session({ id: "old", updatedAt: "2026-11-01T00:00:00Z" }) },
			{ nodeID: "n1", session: session({ id: "new", updatedAt: "2026-11-12T00:00:00Z" }) },
			{ nodeID: "n1", session: session({ id: "unknown" }) },
		];
		const sorted = sortSessionsByActivity(refs);
		expect(sorted.map((ref) => ref.session.id)).toEqual(["new", "old", "unknown"]);
	});

	it("归档会话排到未归档之后", () => {
		const refs = [
			{ nodeID: "n1", session: session({ id: "done", updatedAt: "2026-11-30T04:00:00Z" }) },
			{ nodeID: "n1", session: session({ id: "active", updatedAt: "2026-11-30T01:00:00Z" }) },
		];
		const sorted = sortSessionsByActivity(refs, (ref) => ref.session.id === "done");
		expect(sorted.map((ref) => ref.session.id)).toEqual(["active", "done"]);
	});

	it("两个分区内部仍按活动时间倒序", () => {
		const refs = [
			{ nodeID: "n1", session: session({ id: "old-archived", updatedAt: "2026-11-01T00:00:00Z" }) },
			{ nodeID: "n1", session: session({ id: "old-active", updatedAt: "2026-11-02T00:00:00Z" }) },
			{ nodeID: "n1", session: session({ id: "new-archived", updatedAt: "2026-11-03T00:00:00Z" }) },
			{ nodeID: "n1", session: session({ id: "new-active", updatedAt: "2026-11-04T00:00:00Z" }) },
		];
		const sorted = sortSessionsByActivity(refs, (ref) => ref.session.id.endsWith("archived"));
		expect(sorted.map((ref) => ref.session.id)).toEqual([
			"new-active",
			"old-active",
			"new-archived",
			"old-archived",
		]);
	});
});

describe("recentProjectOptions", () => {
	it("按出现顺序去重，跳过没有项目的行", () => {
		const options = recentProjectOptions([
			{ projectKey: "repo-a", projectName: "A" },
			{ projectKey: null, projectName: "" },
			{ projectKey: "repo-b", projectName: "B" },
			{ projectKey: "repo-a", projectName: "A" },
		]);
		expect(options).toEqual([
			{ key: "repo-a", label: "A" },
			{ key: "repo-b", label: "B" },
		]);
	});

	it("没有名字时退回键本身", () => {
		expect(recentProjectOptions([{ projectKey: "repo-a", projectName: "" }])).toEqual([
			{ key: "repo-a", label: "repo-a" },
		]);
	});
});

describe("nextRecentLimit", () => {
	it("列表为空时不把已露出的条数压到 0", () => {
		expect(nextRecentLimit(5, 0, 5)).toBe(5);
	});

	it("按一页推进并封顶到总数", () => {
		expect(nextRecentLimit(5, 12, 5)).toBe(10);
		expect(nextRecentLimit(10, 12, 5)).toBe(12);
	});
});
