// @vitest-environment jsdom
import type { ApiClient } from "@lework/api";
import { cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useCatalog } from "./use-catalog";

afterEach(cleanup);

const catalog = { skills: [], commands: [{ name: "review", description: "" }] };

describe("useCatalog", () => {
	it("成功时返回目录", async () => {
		const client = { listCatalog: vi.fn(async () => catalog) } as unknown as ApiClient;
		const { result } = renderHook(() => useCatalog(client, "n1", "/work", true));
		await waitFor(() => expect(result.current.catalog).toEqual(catalog));
	});

	it("请求失败时隐藏选择器而不是抛错", async () => {
		const client = {
			listCatalog: vi.fn(async () => {
				throw new Error("offline");
			}),
		} as unknown as ApiClient;
		const { result } = renderHook(() => useCatalog(client, "n1", "/work", true));
		await waitFor(() => expect(result.current.loading).toBe(false));
		expect(result.current.catalog).toBeUndefined();
	});

	it("旧客户端没有 listCatalog 时按不支持处理", async () => {
		const { result } = renderHook(() =>
			useCatalog({} as unknown as ApiClient, "n1", "/work", true),
		);
		await waitFor(() => expect(result.current.loading).toBe(false));
		expect(result.current.catalog).toBeUndefined();
	});
});
