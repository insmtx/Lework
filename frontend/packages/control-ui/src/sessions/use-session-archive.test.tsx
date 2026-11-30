// @vitest-environment jsdom

import { sessionArchiveKey } from "@lework/api";
import { act, renderHook, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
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
	expect(result.current.isMarkedArchived("n1", "s1")).toBe(false);
});

it("取消归档写入失败不把从未归档的会话标成已归档", async () => {
	const api = client({});
	api.setPreference = vi.fn().mockRejectedValue(new Error("boom"));
	const { result } = renderHook(() => useSessionArchive(api as unknown as ApiClient));
	await waitFor(() => expect(api.getPreferences).toHaveBeenCalled());
	await act(async () => {
		await result.current.setArchived("n1", "s1", false);
	});
	expect(result.current.isMarkedArchived("n1", "s1")).toBe(false);
});

it("归档写入失败恢复原有归档值", async () => {
	const api = client({ [sessionArchiveKey("n1", "s1")]: "1" });
	api.setPreference = vi.fn().mockRejectedValue(new Error("boom"));
	const { result } = renderHook(() => useSessionArchive(api as unknown as ApiClient));
	await waitFor(() => expect(result.current.isArchived("n1", "s1")).toBe(true));
	await act(async () => {
		await result.current.setArchived("n1", "s1", false);
	});
	expect(result.current.isMarkedArchived("n1", "s1")).toBe(true);
});

it("读取偏好失败不抛错且保持未归档", async () => {
	const api = client({});
	api.getPreferences = vi.fn().mockRejectedValue(new Error("boom"));
	const { result } = renderHook(() => useSessionArchive(api as unknown as ApiClient));
	await waitFor(() => expect(api.getPreferences).toHaveBeenCalled());
	expect(result.current.isArchived("n1", "s1")).toBe(false);
});

it("reload 重新读取并拾取新归档键", async () => {
	const api = client({});
	const { result } = renderHook(() => useSessionArchive(api as unknown as ApiClient));
	await waitFor(() => expect(api.getPreferences).toHaveBeenCalled());
	expect(result.current.isArchived("n1", "s1")).toBe(false);
	api.getPreferences.mockResolvedValue({ [sessionArchiveKey("n1", "s1")]: "1" });
	act(() => result.current.reload());
	await waitFor(() => expect(result.current.isArchived("n1", "s1")).toBe(true));
});

it("归档后只标记，重新加载前不改变排序用的归档集合", async () => {
	const api = client({});
	const { result } = renderHook(() => useSessionArchive(api as unknown as ApiClient));
	await waitFor(() => expect(api.getPreferences).toHaveBeenCalled());

	await act(async () => {
		await result.current.setArchived("n1", "s1", true);
	});
	expect(result.current.isMarkedArchived("n1", "s1")).toBe(true);
	expect(result.current.isArchived("n1", "s1")).toBe(false);

	api.getPreferences.mockResolvedValue({ [sessionArchiveKey("n1", "s1")]: "1" });
	act(() => result.current.reload());
	await waitFor(() => expect(result.current.isArchived("n1", "s1")).toBe(true));
});
