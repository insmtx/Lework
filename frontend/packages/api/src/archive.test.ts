import { describe, expect, it } from "vitest";
import {
	archivedSessionKeys,
	isSessionArchived,
	sessionArchiveKey,
	sessionArchiveValue,
	withSessionArchived,
} from "./archive";

describe("sessionArchiveKey", () => {
	it("节点与会话都进入键，避免同名会话串台", () => {
		expect(sessionArchiveKey("node_1", "ses_2")).toBe("session.archived.node_1.ses_2");
	});
});

describe("archivedSessionKeys", () => {
	it("只收集前缀匹配且值非空的键", () => {
		const keys = archivedSessionKeys({
			"session.archived.node_1.ses_2": "1",
			"session.archived.node_1.ses_3": "",
			"inbox.dir.node_1": "/work",
		});
		expect([...keys]).toEqual(["session.archived.node_1.ses_2"]);
	});
});

describe("isSessionArchived", () => {
	it("按完整键判断，node 不同即不归档", () => {
		const keys = new Set([sessionArchiveKey("node_1", "ses_2")]);
		expect(isSessionArchived(keys, "node_1", "ses_2")).toBe(true);
		expect(isSessionArchived(keys, "node_2", "ses_2")).toBe(false);
	});
});

describe("sessionArchiveValue", () => {
	it("归档写 1，取消写空串", () => {
		expect(sessionArchiveValue(true)).toBe("1");
		expect(sessionArchiveValue(false)).toBe("");
	});
});

describe("withSessionArchived", () => {
	it("归档新增键，取消删除键且不修改原对象", () => {
		const original: Record<string, string> = { "inbox.dir.node_1": "/work" };
		const archived = withSessionArchived(original, "node_1", "ses_2", true);
		expect(archived["session.archived.node_1.ses_2"]).toBe("1");
		expect(original["session.archived.node_1.ses_2"]).toBeUndefined();
		const cleared = withSessionArchived(archived, "node_1", "ses_2", false);
		expect(cleared["session.archived.node_1.ses_2"]).toBeUndefined();
	});
});
