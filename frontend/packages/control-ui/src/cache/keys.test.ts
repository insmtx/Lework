import { describe, expect, it } from "vitest";
import { cacheKeys, resolveNamespace } from "./keys";

describe("resolveNamespace", () => {
	it("忽略结尾斜杠与 /v1", async () => {
		const a = await resolveNamespace("http://le.ckeyer.com/v1/", "http://x");
		const b = await resolveNamespace("http://le.ckeyer.com", "http://x");
		expect(a).toBe(b);
		expect(a).toHaveLength(16);
	});

	it("不同地址得到不同命名空间", async () => {
		const a = await resolveNamespace("http://a.example.com", "http://x");
		const b = await resolveNamespace("http://b.example.com", "http://x");
		expect(a).not.toBe(b);
	});

	it("地址为空时使用 origin", async () => {
		const a = await resolveNamespace(null, "http://127.0.0.1:47830");
		const b = await resolveNamespace("http://127.0.0.1:47830", "http://x");
		expect(a).toBe(b);
	});
});

describe("cacheKeys", () => {
	it("所有 key 都带命名空间前缀且目录缺省为空串", () => {
		const keys = cacheKeys("abc");
		expect(keys.nodes()).toBe("abc:nodes");
		expect(keys.sessions("n1", undefined)).toBe("abc:sessions:n1:");
		expect(keys.childSessions("n1", "s1", undefined)).toBe("abc:child-sessions:n1:s1:");
		expect(keys.messages("n1", "s1")).toBe("abc:messages:n1:s1");
	});
});
