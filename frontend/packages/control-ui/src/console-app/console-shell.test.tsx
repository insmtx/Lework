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
				listNodes: vi.fn().mockResolvedValue([]),
				listProjects: vi.fn().mockResolvedValue([]),
				listSessions: vi.fn().mockResolvedValue([]),
				getOverview: vi.fn().mockResolvedValue([]),
				getPreferences: vi.fn().mockResolvedValue({}),
				setPreference: vi.fn().mockResolvedValue(undefined),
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

vi.mock("@lework/ui/hooks/use-mobile", () => ({ useIsMobile: () => false }));
vi.mock("../use-control-events", () => ({ useControlEvents: () => ({ connected: false }) }));

// 命名空间哈希走 crypto.subtle，会占用线程池；本文件只验证接线，固定命名空间
// 保证断言不受并行测试调度影响（哈希本身在 keys.test.ts 覆盖）。
vi.mock("../cache/keys", () => ({ resolveNamespace: async () => "test-ns" }));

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

	// 缓存客户端的命名空间走 crypto.subtle，落地时机不受 fake timers 控制；
	// 用轮询代替固定次数的微任务 flush，避免偶发失败。
	async function waitForText(text: string) {
		await act(async () => {
			await vi.waitFor(
				() => {
					if (!container.textContent?.includes(text)) throw new Error(`等待「${text}」`);
				},
				{ timeout: 3_000, interval: 20 },
			);
		});
	}

	it("re-checks the gate when the shared client reports a 401", async () => {
		const navigation = createConsoleNavigation({ pathname: "/chat", push: () => undefined });

		await act(async () => {
			root.render(<ConsoleShell navigation={navigation}>content</ConsoleShell>);
		});
		await waitForText("content");
		expect(me).toHaveBeenCalledTimes(1);

		await act(async () => {
			captured.onUnauthorized?.();
		});
		await act(async () => {
			await vi.waitFor(() => expect(me).toHaveBeenCalledTimes(2), { timeout: 3_000, interval: 20 });
		});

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
		await waitForText("连接不上控制面");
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
		// 超时回调之后还要查缓存，切回真实计时器轮询结果。
		vi.useRealTimers();
		await waitForText("连接不上控制面");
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
		await waitForText("登录控制面");

		// /api/me 只探测一次：401 不再触发 onUnauthorized，避免重挂循环。
		const meCalls = fetchMock.mock.calls.filter(([url]) => String(url) === "/api/me");
		expect(meCalls).toHaveLength(1);
		expect(fetchMock).toHaveBeenCalledTimes(2);
	});
});
