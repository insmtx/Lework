import { describe, expect, it } from "vitest";
import {
	createTargetStore,
	parseStoredTarget,
	storedTargetSelection,
	type TargetKV,
} from "./target";

function memoryKV(): TargetKV & { values: Map<string, string> } {
	const values = new Map<string, string>();
	return {
		values,
		async getItem(key) {
			return values.get(key) ?? null;
		},
		async setItem(key, value) {
			values.set(key, value);
		},
	};
}

describe("parseStoredTarget", () => {
	it("读取合法记录，空串项目归一为我的目录", () => {
		expect(parseStoredTarget('{"nodeID":"n1","projectKey":"p1"}')).toEqual({
			nodeID: "n1",
			projectKey: "p1",
		});
		expect(parseStoredTarget('{"nodeID":"n1","projectKey":""}')).toEqual({
			nodeID: "n1",
			projectKey: null,
		});
	});

	it("坏数据或缺字段都当作没记过", () => {
		expect(parseStoredTarget(null)).toBeNull();
		expect(parseStoredTarget("not json")).toBeNull();
		expect(parseStoredTarget('{"projectKey":"p1"}')).toBeNull();
		expect(parseStoredTarget('{"nodeID":"n1","projectKey":1}')).toBeNull();
	});
});

describe("storedTargetSelection", () => {
	it("节点可用时恢复选择，离线时整条忽略", () => {
		expect(storedTargetSelection({ nodeID: "n1", projectKey: "p1" }, ["n1", "n2"])).toEqual({
			nodeID: "n1",
			projectKey: "p1",
		});
		expect(storedTargetSelection({ nodeID: "n1", projectKey: "p1" }, ["n2"])).toBeNull();
		expect(storedTargetSelection(null, ["n1"])).toBeNull();
	});
});

describe("createTargetStore", () => {
	it("保存后能读回同一目标", async () => {
		const kv = memoryKV();
		const store = createTargetStore(kv);
		await store.save({ nodeID: "n1", projectKey: "p1" });
		await expect(store.load()).resolves.toEqual({ nodeID: "n1", projectKey: "p1" });
	});

	it("读取异常时返回 null，不向页面抛错", async () => {
		const store = createTargetStore({
			async getItem() {
				throw new Error("storage down");
			},
			async setItem() {
				// 本用例只验证读取失败。
			},
		});
		await expect(store.load()).resolves.toBeNull();
	});
});
