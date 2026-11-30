import { describe, expect, it, vi } from "vitest";
import { type PrefetchPort, runPrefetch } from "./prefetch";

function port(overrides: Partial<PrefetchPort> = {}): PrefetchPort {
	return {
		me: vi.fn().mockResolvedValue({}),
		listNodes: vi.fn().mockResolvedValue([{ id: "n1" }]),
		getNodeProjects: vi.fn().mockResolvedValue([{ canonical: "/work/a" }]),
		listSessions: vi.fn().mockResolvedValue([{ id: "s1" }, { id: "s2" }]),
		listMessages: vi.fn().mockResolvedValue({ messages: [] }),
		hasMessages: vi.fn().mockResolvedValue(false),
		getPrefetchedAt: vi.fn().mockResolvedValue(null),
		setPrefetchedAt: vi.fn().mockResolvedValue(undefined),
		...overrides,
	};
}

describe("runPrefetch", () => {
	it("预取未打开过的会话首页消息", async () => {
		const p = port();
		await runPrefetch(p, Date.now());
		expect(p.listMessages).toHaveBeenCalledTimes(2);
		expect(p.listMessages).toHaveBeenCalledWith("n1", "s1");
		expect(p.setPrefetchedAt).toHaveBeenCalled();
	});

	it("跳过已有消息的会话", async () => {
		const p = port({ hasMessages: vi.fn().mockResolvedValue(true) });
		await runPrefetch(p);
		expect(p.listMessages).not.toHaveBeenCalled();
	});

	it("单个会话失败继续下一个", async () => {
		const listMessages = vi
			.fn()
			.mockRejectedValueOnce(new Error("boom"))
			.mockResolvedValueOnce({ messages: [] });
		const p = port({ listMessages });
		await runPrefetch(p);
		expect(listMessages).toHaveBeenCalledTimes(2);
	});

	it("网络失败停止本轮", async () => {
		const p = port({ listSessions: vi.fn().mockRejectedValue(new TypeError("Failed to fetch")) });
		await expect(runPrefetch(p)).resolves.toBeUndefined();
		expect(p.listMessages).not.toHaveBeenCalled();
		expect(p.setPrefetchedAt).not.toHaveBeenCalled();
	});

	it("一小时内不重复预取", async () => {
		const p = port({ getPrefetchedAt: vi.fn().mockResolvedValue(Date.now()) });
		await runPrefetch(p);
		expect(p.listNodes).not.toHaveBeenCalled();
	});
});
