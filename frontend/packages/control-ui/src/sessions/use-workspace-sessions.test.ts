import { describe, expect, it, vi } from "vitest";
import type { ApiClient } from "../types";
import { fetchWorkspaceSessions } from "./use-workspace-sessions";

function client(listSessions: (node: string) => Promise<unknown>): ApiClient {
	return { listSessions } as unknown as ApiClient;
}

describe("fetchWorkspaceSessions", () => {
	it("单节点失败只跳过该节点", async () => {
		const listSessions = vi.fn(async (node: string) => {
			if (node === "bad") throw new Error("offline");
			return [{ id: `s-${node}` }];
		});
		const result = await fetchWorkspaceSessions(client(listSessions), ["ok", "bad"]);
		expect(result.error).toBeNull();
		expect(result.sessions.map((ref) => ref.session.id)).toEqual(["s-ok"]);
	});

	it("全部失败才报错", async () => {
		const result = await fetchWorkspaceSessions(
			client(async () => {
				throw new Error("offline");
			}),
			["a", "b"],
		);
		expect(result.sessions).toEqual([]);
		expect(result.error).toBe("无法读取节点会话");
	});

	it("没有节点时不发请求", async () => {
		const listSessions = vi.fn();
		const result = await fetchWorkspaceSessions(client(listSessions), []);
		expect(listSessions).not.toHaveBeenCalled();
		expect(result).toEqual({ sessions: [], error: null });
	});
});
