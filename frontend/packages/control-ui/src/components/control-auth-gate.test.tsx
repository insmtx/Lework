// @vitest-environment jsdom
import { type ApiClient, ApiError } from "@lework/api";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { CacheSource } from "../cache/client";
import { ControlApiProvider } from "../context";
import { ControlAuthGate, formatAuthError } from "./control-auth-gate";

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

function fakeClient(
	me: () => Promise<unknown>,
	methods = { initialized: true, registration_mode: "closed" },
): ApiClient {
	return {
		me,
		logout: vi.fn(),
		getAuthMethods: vi.fn().mockResolvedValue(methods),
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

	it("open 模式已有账号时仍显示注册入口并进入注册表单", async () => {
		await render(
			fakeClient(
				async () => {
					throw new ApiError(401, "unauthorized", "unauthorized");
				},
				{ initialized: true, registration_mode: "open" },
			),
			fakeCache(false),
		);

		const toggle = Array.from(container.querySelectorAll("button")).find((button) =>
			button.textContent?.includes("还没有账号？注册"),
		);
		expect(toggle).toBeTruthy();
		await act(async () => {
			toggle?.click();
		});
		expect(container.textContent).toContain("注册账号");
		expect(container.textContent).toContain("注册并登录");
	});

	it("匿名登录态也显示修改服务地址入口", async () => {
		await act(async () => {
			root.render(
				<ControlApiProvider
					client={fakeClient(async () => {
						throw new ApiError(401, "unauthorized", "unauthorized");
					})}
					cache={fakeCache(false)}
				>
					<ControlAuthGate canEditServerAddress>离线内容</ControlAuthGate>
				</ControlApiProvider>,
			);
		});
		await act(async () => {
			await new Promise((resolve) => setTimeout(resolve, 0));
		});

		expect(container.textContent).toContain("登录控制面");
		expect(container.textContent).toContain("修改服务地址");
	});

	it("closed 模式不显示注册入口", async () => {
		await render(
			fakeClient(
				async () => {
					throw new ApiError(401, "unauthorized", "unauthorized");
				},
				{ initialized: true, registration_mode: "closed" },
			),
			fakeCache(false),
		);

		expect(container.textContent).not.toContain("注册");
	});
});

describe("formatAuthError", () => {
	it("把后端错误码翻译成可照做的提示", () => {
		expect(formatAuthError(new ApiError(409, "email_taken", "email already registered"))).toBe(
			"该邮箱已注册",
		);
		expect(formatAuthError(new ApiError(400, "invalid_request", "invalid request"))).toContain(
			"至少 8 位",
		);
	});
});
