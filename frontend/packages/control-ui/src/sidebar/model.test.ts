import { describe, expect, it } from "vitest";
import type { ProjectSummary, Session } from "../types";
import { buildSidebarGroups, formatRelativeTime, RECENT_SESSION_LIMIT } from "./model";

function project(key: string, canonical: string, nodeID = "node-1"): ProjectSummary {
	return {
		key,
		id: key,
		canonical,
		nodes: [{ node_id: nodeID, online: true, last_seen: "" }],
		last_seen: "2026-11-01T00:00:00Z",
	};
}

function ref(
	nodeID: string,
	id: string,
	at: string,
	directory = "/work/a",
): { nodeID: string; session: Session } {
	return { nodeID, session: { id, title: id, projectID: "proj-a", directory, updatedAt: at } };
}

describe("buildSidebarGroups", () => {
	it("每个项目最多 3 条，仍统计总数", () => {
		const rows = ["s1", "s2", "s3", "s4"].map((id) =>
			ref("node-1", id, `2026-11-30T0${id[1]}:00:00Z`),
		);
		const result = buildSidebarGroups([project("proj-a", "/work/a")], rows, ["node-1"]);
		expect(result.groups[0]!.recent).toHaveLength(RECENT_SESSION_LIMIT);
		expect(result.groups[0]!.total).toBe(4);
	});

	it("等待审批的会话优先占名额", () => {
		const rows = [
			ref("node-1", "s1", "2026-11-30T01:00:00Z"),
			ref("node-1", "s2", "2026-11-30T02:00:00Z"),
			ref("node-1", "s3", "2026-11-30T03:00:00Z"),
			ref("node-1", "s4", "2026-11-30T04:00:00Z"),
		];
		const result = buildSidebarGroups([project("proj-a", "/work/a")], rows, ["node-1"], (_n, id) =>
			id === "s1" ? "waiting_permission" : "idle",
		);
		expect(result.groups[0]!.recent[0]!.session.id).toBe("s1");
	});

	it("运行中的会话全部露出，不被固定 3 条截断", () => {
		const rows = [
			ref("node-1", "r1", "2026-11-30T01:00:00Z"),
			ref("node-1", "r2", "2026-11-30T02:00:00Z"),
			ref("node-1", "r3", "2026-11-30T03:00:00Z"),
			ref("node-1", "r4", "2026-11-30T04:00:00Z"),
			ref("node-1", "idle", "2026-11-30T05:00:00Z"),
		];
		const result = buildSidebarGroups([project("proj-a", "/work/a")], rows, ["node-1"], (_n, id) =>
			id.startsWith("r") ? "running" : "idle",
		);
		expect(result.groups[0]!.recent.map((row) => row.session.id)).toEqual(["r4", "r3", "r2", "r1"]);
		expect(result.groups[0]!.total).toBe(5);
	});

	it("少于 3 条运行中时仍露出 3 条，并让运行中可见", () => {
		const rows = [
			ref("node-1", "run", "2026-11-30T01:00:00Z"),
			ref("node-1", "i1", "2026-11-30T02:00:00Z"),
			ref("node-1", "i2", "2026-11-30T03:00:00Z"),
			ref("node-1", "i3", "2026-11-30T04:00:00Z"),
			ref("node-1", "i4", "2026-11-30T05:00:00Z"),
		];
		const result = buildSidebarGroups([project("proj-a", "/work/a")], rows, ["node-1"], (_n, id) =>
			id === "run" ? "running" : "idle",
		);
		expect(result.groups[0]!.recent.map((row) => row.session.id)).toEqual(["run", "i4", "i3"]);
	});

	it("归档会话先让位给未归档，即使它更新", () => {
		const rows = [
			ref("node-1", "done", "2026-11-30T04:00:00Z"),
			ref("node-1", "active", "2026-11-30T01:00:00Z"),
		];
		const result = buildSidebarGroups(
			[project("proj-a", "/work/a")],
			rows,
			["node-1"],
			() => "idle",
			(_node, id) => id === "done",
		);
		expect(result.groups[0]!.recent.map((row) => row.session.id)).toEqual(["active", "done"]);
	});

	it("归档会话等待审批也不插队", () => {
		const rows = ["s1", "s2", "s3", "s4"].map((id) =>
			ref("node-1", id, `2026-11-30T0${id[1]}:00:00Z`),
		);
		const result = buildSidebarGroups(
			[project("proj-a", "/work/a")],
			rows,
			["node-1"],
			(_n, id) => (id === "s1" ? "waiting_permission" : "idle"),
			(_n, id) => id === "s1",
		);
		expect(result.groups[0]!.recent.map((row) => row.session.id)).not.toContain("s1");
	});

	it("离线节点的会话不出现", () => {
		const rows = [
			ref("node-1", "on", "2026-11-30T01:00:00Z"),
			ref("node-2", "off", "2026-11-30T02:00:00Z"),
		];
		const p = project("proj-a", "/work/a");
		p.nodes = [
			{ node_id: "node-1", online: true, last_seen: "" },
			{ node_id: "node-2", online: false, last_seen: "" },
		];
		const result = buildSidebarGroups([p], rows, ["node-1"]);
		expect(result.groups[0]!.recent.map((row) => row.session.id)).toEqual(["on"]);
		expect(result.ungrouped).toBeNull();
	});

	it("节点未关联项目时该节点会话进入未分组", () => {
		const rows = [
			ref("node-1", "grouped", "2026-11-30T01:00:00Z"),
			ref("node-2", "stray", "2026-11-30T02:00:00Z"),
		];
		const p = project("proj-a", "/work/a");
		p.nodes = [{ node_id: "node-1", online: true, last_seen: "" }];
		const result = buildSidebarGroups([p], rows, ["node-1", "node-2"]);
		expect(result.ungrouped?.recent.map((row) => row.session.id)).toEqual(["stray"]);
		expect(result.groups[0]!.recent.map((row) => row.session.id)).toEqual(["grouped"]);
	});

	it("不归属任何项目的会话进入未分组", () => {
		// 没有 projectID，目录也不在项目 canonical 下：模拟「我的目录」在项目外的会话。
		const loose: { nodeID: string; session: Session } = {
			nodeID: "node-1",
			session: {
				id: "loose",
				title: "loose",
				directory: "/tmp/loose",
				updatedAt: "2026-11-30T01:00:00Z",
			},
		};
		const result = buildSidebarGroups([project("proj-a", "/work/a")], [loose], ["node-1"]);
		expect(result.ungrouped?.recent.map((row) => row.session.id)).toEqual(["loose"]);
	});

	it("项目按组内最新活动倒序", () => {
		const a = project("a", "/work/a");
		const b = project("b", "/work/b");
		const rows = [
			{
				nodeID: "node-1",
				session: {
					id: "a1",
					projectID: "a",
					directory: "/work/a",
					updatedAt: "2026-11-01T00:00:00Z",
				},
			},
			{
				nodeID: "node-1",
				session: {
					id: "b1",
					projectID: "b",
					directory: "/work/b",
					updatedAt: "2026-11-30T00:00:00Z",
				},
			},
		];
		expect(
			buildSidebarGroups([a, b], rows, ["node-1"]).groups.map((group) => group.project.key),
		).toEqual(["b", "a"]);
	});

	it("已归档项目即使有更新活动也沉底", () => {
		const active = project("active", "/work/active");
		const archived = { ...project("archived", "/work/archived"), archived: true };
		const rows = [
			{
				nodeID: "node-1",
				session: {
					id: "a1",
					projectID: "active",
					directory: "/work/active",
					updatedAt: "2026-11-01T00:00:00Z",
				},
			},
			{
				nodeID: "node-1",
				session: {
					id: "b1",
					projectID: "archived",
					directory: "/work/archived",
					updatedAt: "2026-11-30T00:00:00Z",
				},
			},
		];
		expect(
			buildSidebarGroups([archived, active], rows, ["node-1"]).groups.map(
				(group) => group.project.key,
			),
		).toEqual(["active", "archived"]);
	});

	it("全组已归档时按最新归档活动排序", () => {
		const rows = [
			ref("node-1", "older", "2026-11-01T00:00:00Z"),
			ref("node-1", "newer", "2026-11-30T00:00:00Z"),
		];
		const result = buildSidebarGroups(
			[project("proj-a", "/work/a")],
			rows,
			["node-1"],
			() => "idle",
			() => true,
		);
		expect(result.groups[0]!.lastActivityAt).toBe(Date.parse("2026-11-30T00:00:00Z"));
	});

	it("相对时间覆盖刚刚/分钟/小时/天", () => {
		const now = Date.parse("2026-11-30T12:00:00Z");
		expect(formatRelativeTime("2026-11-30T11:59:30Z", now)).toBe("刚刚");
		expect(formatRelativeTime("2026-11-30T11:30:00Z", now)).toBe("30 分钟前");
		expect(formatRelativeTime("2026-11-30T10:00:00Z", now)).toBe("2 小时前");
		expect(formatRelativeTime("2026-11-28T12:00:00Z", now)).toBe("2 天前");
		expect(formatRelativeTime(undefined, now)).toBe("");
	});
});
