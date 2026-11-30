// @vitest-environment jsdom
import { act, renderHook, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { sessionArchiveKey } from "@lework/api";
import type { ApiClient } from "../types";
import { useSessionArchive } from "./use-session-archive";

function client(preferences: Record<string, string>) {
	return {
		getPreferences: vi.fn().mockResolvedValue(preferences),
		setPreference: vi.fn().mockResolvedValue(undefined),
	};
}

it("加载归档集合并按节点判断", async () => {
	const api = client({ [sessionArchiveKey("n1", "s1")]: "1" });
	const { result } = renderHook(() => useSessionArchive(api as unknown as ApiClient));
	await waitFor(() => expect(result.current.isArchived("n1", "s1")).toBe(true));
	expect(result.current.isArchived("n2", "s1")).toBe(false);
});

it("写入失败回滚", async () => {
	const api = client({});
	api.setPreference = vi.fn().mockRejectedValue(new Error("boom"));
	const { result } = renderHook(() => useSessionArchive(api as unknown as ApiClient));
	await act(async () => {
		await result.current.setArchived("n1", "s1", true);
	});
	expect(result.current.isArchived("n1", "s1")).toBe(false);
});
