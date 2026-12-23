import { describe, expect, it } from "vitest";
import { filterProjects, isPathPrefix, projectDisplayName } from "./projects";
import type { ProjectSummary } from "./types";

function project(overrides: Partial<ProjectSummary> & { key: string }): ProjectSummary {
	return {
		id: overrides.key,
		canonical: `/work/${overrides.key}`,
		nodes: [{ node_id: "node-1", online: true, last_seen: "2026-12-01T00:00:00Z" }],
		last_seen: "2026-12-01T00:00:00Z",
		...overrides,
	};
}

const empty = { query: "", status: "all" as const, nodeID: null };

describe("projectDisplayName", () => {
	it("按路径所属平台取末段，POSIX 路径中的反斜杠保留为文件名字符", () => {
		expect(projectDisplayName({ canonical: "/work/demo/" })).toBe("demo");
		expect(projectDisplayName({ canonical: "C:\\Users\\me\\repo\\" })).toBe("repo");
		expect(projectDisplayName({ canonical: "C:/Users/me/repo" })).toBe("repo");
		expect(projectDisplayName({ canonical: "/work/a\\b" })).toBe("a\\b");
		expect(projectDisplayName({ canonical: "C:\\Users\\Me\\My Repo #1 (copy)\\" })).toBe(
			"My Repo #1 (copy)",
		);
		expect(projectDisplayName({ canonical: "/work/My Repo 100% #1/" })).toBe("My Repo 100% #1");
	});
});

describe("isPathPrefix", () => {
	it("POSIX 按 / 分段且区分大小写", () => {
		expect(isPathPrefix("/w/rep", "/w/repo")).toBe(false);
		expect(isPathPrefix("/w/repo", "/w/repo/src")).toBe(true);
		expect(isPathPrefix("/w/Repo", "/w/repo/src")).toBe(false);
	});
	it("Windows 兼容反斜杠、末尾分隔符与大小写", () => {
		expect(isPathPrefix("C:\\Work\\Repo", "c:\\work\\repo\\src")).toBe(true);
		expect(isPathPrefix("C:\\Work\\Repo\\", "C:/Work/Repo")).toBe(true);
		expect(isPathPrefix("C:\\Work\\Rep", "C:\\Work\\Repo")).toBe(false);
		expect(isPathPrefix("C:\\", "C:\\repo")).toBe(true);
		expect(isPathPrefix("C:\\Program Files\\My App", "c:\\program files\\my app\\src")).toBe(true);
		expect(isPathPrefix("/w/My Repo", "/w/My Repo/sub dir")).toBe(true);
	});
});

describe("filterProjects", () => {
	it("空查询返回全部项目", () => {
		const items = [project({ key: "a" }), project({ key: "b" })];
		expect(filterProjects(items, empty)).toEqual(items);
	});

	it("按别名、路径与最近会话标题搜索且不区分大小写", () => {
		const items = [
			project({
				key: "a",
				alias: "支付服务",
				canonical: "/work/pay",
				activity: { session_count: 1, recent_title: "修复 Repay" },
			}),
			project({ key: "b", canonical: "/work/Other" }),
		];
		expect(filterProjects(items, { ...empty, query: "支付" }).map((p) => p.key)).toEqual(["a"]);
		expect(filterProjects(items, { ...empty, query: "/WORK/other" }).map((p) => p.key)).toEqual([
			"b",
		]);
		expect(filterProjects(items, { ...empty, query: "repay" }).map((p) => p.key)).toEqual(["a"]);
	});

	it("仅空格查询视为空查询", () => {
		const items = [project({ key: "a" })];
		expect(filterProjects(items, { ...empty, query: "   " })).toHaveLength(1);
	});

	it("按在线状态过滤", () => {
		const items = [
			project({ key: "online" }),
			project({
				key: "offline",
				nodes: [{ node_id: "node-2", online: false, last_seen: "2026-12-01T00:00:00Z" }],
			}),
		];
		expect(filterProjects(items, { ...empty, status: "online" }).map((p) => p.key)).toEqual([
			"online",
		]);
		expect(filterProjects(items, { ...empty, status: "offline" }).map((p) => p.key)).toEqual([
			"offline",
		]);
	});

	it("节点筛选匹配任意节点而不是只看主节点", () => {
		const items = [
			project({
				key: "multi",
				primary_node_id: "node-1",
				nodes: [
					{ node_id: "node-1", online: true, last_seen: "2026-12-01T00:00:00Z" },
					{ node_id: "node-2", online: false, last_seen: "2026-12-01T00:00:00Z" },
				],
			}),
		];
		expect(filterProjects(items, { ...empty, nodeID: "node-2" }).map((p) => p.key)).toEqual([
			"multi",
		]);
		expect(filterProjects(items, { ...empty, nodeID: "node-3" })).toEqual([]);
	});
});
