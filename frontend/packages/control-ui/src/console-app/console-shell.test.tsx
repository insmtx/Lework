// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const me = vi.fn();
let captured: { onUnauthorized?: () => void } = {};
let delegateToReal = false;

vi.mock("@lework/api", async (importOriginal) => {
	const actual = await importOriginal<typeof import("@lework/api")>();
	return {
		...actual,
		createApiClient: (ctx: { onUnauthorized?: () => void }) => {
			captured = ctx;
			if (delegateToReal) return actual.createApiClient(ctx);
			return {
				me,
				logout: vi.fn(),
				listMessages: vi.fn(),
				getAuthMethods: vi
					.fn()
					.mockResolvedValue({ initialized: true, registration_mode: "closed" }),
			};
		},
	};
});

vi.mock("@lework/app-ui", () => ({
	Shell: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

vi.mock("../components/control-account-menu", () => ({
	ControlAccountMenu: () => <div>account</div>,
}));

import { ConsoleShell } from "./console-shell";
import { createConsoleNavigation } from "./navigation";

describe("ConsoleShell", () => {
	let container: HTMLDivElement;
	let root: Root;

	beforeEach(() => {
		me.mockResolvedValue({ kind: "user", role: "admin", user: { id: "u1", email: "a@b.c" } });
		container = document.createElement("div");
		document.body.appendChild(container);
		root = createRoot(container);
	});

	afterEach(() => {
		act(() => root.unmount());
		container.remove();
		delegateToReal = false;
		vi.useRealTimers();
		vi.unstubAllGlobals();
		vi.clearAllMocks();
	});

	it("re-checks the gate when the shared client reports a 401", async () => {
		const navigation = createConsoleNavigation({ pathname: "/chat", push: () => undefined });

		await act(async () => {
			root.render(<ConsoleShell navigation={navigation}>content</ConsoleShell>);
		});
		// 缓存客户端在 me() 成功后还要落一次本地元数据，多等一个宏任务让门禁完成重渲染。
		await act(async () => {
			await new Promise((resolve) => setTimeout(resolve, 0));
		});

		expect(container.textContent).toContain("content");
		expect(me).toHaveBeenCalledTimes(1);

		await act(async () => {
			captured.onUnauthorized?.();
			await Promise.resolve();
		});

		expect(me).toHaveBeenCalledTimes(2);
		expect(container.textContent).toContain("content");
	});

	it("offers the address dialog when the control plane is unreachable", async () => {
		me.mockRejectedValueOnce(new Error("ECONNREFUSED"));

		await act(async () => {
			root.render(
				<ConsoleShell navigation={undefined} canEditServerAddress onReload={() => undefined}>
					content
				</ConsoleShell>,
			);
		});
		// me() 失败后门禁还要查一次本地缓存，多等一个宏任务再断言。
		await act(async () => {
			await new Promise((resolve) => setTimeout(resolve, 0));
		});

		expect(container.textContent).toContain("连接不上控制面");
		expect(container.textContent).toContain("修改服务地址");

		await act(async () => {
			[...container.querySelectorAll("button")]
				.find((button) => button.textContent?.includes("修改服务地址"))
				?.click();
		});

		expect(document.body.textContent).toContain("填写控制面地址");
	});

	it("me() 挂起时超时落到连接失败页", async () => {
		vi.useFakeTimers();
		me.mockReturnValue(new Promise(() => undefined));

		await act(async () => {
			root.render(<ConsoleShell navigation={undefined}>content</ConsoleShell>);
		});
		expect(container.textContent).toContain("正在连接控制面");

		await act(async () => {
			await vi.advanceTimersByTimeAsync(10_000);
		});
		// 超时后门禁还要异步查一次缓存；多刷几轮微任务，避免与内存存储的
		// promise 链抢时序（只刷一次在不同机器上会偶发失败）。
		await act(async () => {
			for (let i = 0; i < 10; i += 1) await Promise.resolve();
		});

		expect(container.textContent).toContain("连接不上控制面");
		expect(container.textContent).toContain("连接控制面超时");
	});

	it("me() 自身 401 时停在登录表单，不会无限重挂", async () => {
		delegateToReal = true;
		const fetchMock = vi.fn((_url: string) =>
			Promise.resolve(new Response(JSON.stringify({ code: "unauthorized" }), { status: 401 })),
		);
		vi.stubGlobal("fetch", fetchMock);

		await act(async () => {
			root.render(<ConsoleShell>content</ConsoleShell>);
		});
		await act(async () => {
			await Promise.resolve();
		});
		// 缓存客户端在 401 前会先完成本地元数据读写，多刷几轮微任务。
		await act(async () => {
			for (let i = 0; i < 10; i += 1) await Promise.resolve();
		});

		expect(container.textContent).toContain("登录控制面");
		// /api/me 只探测一次：401 不再触发 onUnauthorized，避免重挂循环。
		const meCalls = fetchMock.mock.calls.filter(([url]) => String(url) === "/api/me");
		expect(meCalls).toHaveLength(1);
		expect(fetchMock).toHaveBeenCalledTimes(2);
	});
});
