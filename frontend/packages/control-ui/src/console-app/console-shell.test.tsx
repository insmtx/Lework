// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const me = vi.fn();
let captured: { onUnauthorized?: () => void } = {};

vi.mock("@lework/api", async (importOriginal) => ({
	...(await importOriginal<typeof import("@lework/api")>()),
	createApiClient: (ctx: { onUnauthorized?: () => void }) => {
		captured = ctx;
		return {
			me,
			logout: vi.fn(),
			getAuthMethods: vi.fn().mockResolvedValue({ initialized: true, registration_mode: "closed" }),
		};
	},
}));

vi.mock("@lework/app-ui", () => ({
	Shell: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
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
		vi.clearAllMocks();
	});

	it("re-checks the gate when the shared client reports a 401", async () => {
		const navigation = createConsoleNavigation({ pathname: "/chat", push: () => {} });

		await act(async () => {
			root.render(<ConsoleShell navigation={navigation}>content</ConsoleShell>);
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
				<ConsoleShell navigation={undefined} canEditServerAddress onReload={() => {}}>
					content
				</ConsoleShell>,
			);
		});

		expect(container.textContent).toContain("连接不上控制面");
		expect(container.textContent).toContain("修改服务地址");
	});
});
