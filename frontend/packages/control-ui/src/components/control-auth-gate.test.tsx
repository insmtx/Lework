// @vitest-environment jsdom
import { type ApiClient, ApiError } from "@lework/api";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { CacheSource } from "../cache/client";
import { ControlApiProvider } from "../context";
import { ControlAuthGate } from "./control-auth-gate";

function fakeCache(hasCache: boolean): CacheSource {
	return {
		getStatus: () => ({ offline: false, lastSyncedAt: 1 }),
		subscribe: () => () => undefined,
		hasCache: vi.fn().mockResolvedValue(hasCache),
		clear: vi.fn().mockResolvedValue(undefined),
		markOffline: vi.fn(),
		pruneStale: vi.fn().mockResolvedValue(undefined),
		prefetch: vi.fn().mockResolvedValue(undefined),
		readMessages: vi.fn().mockResolvedValue(null),
		replaceMessages: vi.fn().mockResolvedValue(undefined),
	};
}

function fakeClient(me: () => Promise<unknown>): ApiClient {
	return {
		me,
		logout: vi.fn(),
		getAuthMethods: vi.fn().mockResolvedValue({ initialized: true, registration_mode: "closed" }),
	} as unknown as ApiClient;
}

describe("ControlAuthGate 离线分支", () => {
	let container: HTMLDivElement;
	let root: ReturnType<typeof createRoot>;

	beforeEach(() => {
		container = document.createElement("div");
		document.body.appendChild(container);
		root = createRoot(container);
	});

	afterEach(() => {
		act(() => root.unmount());
		container.remove();
	});

	const render = async (client: ApiClient, cache: CacheSource) => {
		await act(async () => {
			root.render(
				<ControlApiProvider client={client} cache={cache}>
					<ControlAuthGate>离线内容</ControlAuthGate>
				</ControlApiProvider>,
			);
		});
		await act(async () => {
			await new Promise((resolve) => setTimeout(resolve, 0));
		});
	};

	it("有缓存且登录过时进入离线控制台", async () => {
		const cache = fakeCache(true);
		await render(
			fakeClient(async () => {
				throw new TypeError("Failed to fetch");
			}),
			cache,
		);

		expect(container.textContent).toContain("离线内容");
		expect(cache.markOffline).toHaveBeenCalled();
	});

	it("5xx 不进入离线模式", async () => {
		await render(
			fakeClient(async () => {
				throw new ApiError(500, "x", "服务异常");
			}),
			fakeCache(true),
		);

		expect(container.textContent).toContain("连接不上控制面");
		expect(container.textContent).not.toContain("离线内容");
	});

	it("没有缓存时保留错误页", async () => {
		await render(
			fakeClient(async () => {
				throw new TypeError("Failed to fetch");
			}),
			fakeCache(false),
		);

		expect(container.textContent).toContain("连接不上控制面");
		expect(container.textContent).not.toContain("离线内容");
	});
});
