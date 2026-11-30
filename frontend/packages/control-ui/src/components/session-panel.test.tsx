// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { NodeView, Session } from "../types";
import { SessionPanel } from "./session-panel";

// xterm 需要真实终端环境，jsdom 里只验证它是否被渲染，用桩替代。
vi.mock("./terminal-panel", () => ({
	TerminalPanel: () => <div data-testid="terminal-panel" />,
}));

const noop = async () => undefined;

const node: NodeView = {
	id: "n1",
	name: "node",
	os: "linux",
	arch: "x64",
	agent_version: "1.0.0",
	capabilities: [],
	connected: true,
	last_seen: "",
};

function renderPanel(session: Session, offline = false) {
	render(
		<SessionPanel
			node={node}
			session={session}
			messages={[]}
			permissions={[]}
			forms={[]}
			streamConnected
			loadingMessages={false}
			interrupting={false}
			onSend={noop}
			onInterrupt={noop}
			onSubmitForm={noop}
			onCancelForm={noop}
			onResolvePermission={noop}
			onRefresh={() => undefined}
			hasOlder={false}
			loadingOlder={false}
			onLoadOlder={noop}
			offline={offline}
		/>,
	);
}

afterEach(cleanup);

describe("SessionPanel 引擎入口", () => {
	it("codex 会话不渲染终端页签，并显示引擎徽标", () => {
		renderPanel({ id: "thr_1", engine: "codex" });

		expect(screen.queryByRole("button", { name: /terminal/i })).toBeNull();
		expect(screen.getByText("Codex")).toBeTruthy();
		expect(screen.getByLabelText("Send prompt")).toBeTruthy();
	});

	it("opencode 会话保留终端页签", () => {
		renderPanel({ id: "ses_1", engine: "opencode" });

		expect(screen.getByRole("button", { name: /terminal/i })).toBeTruthy();
		expect(screen.getByText("OpenCode")).toBeTruthy();
	});

	it("离线时禁用输入", () => {
		renderPanel({ id: "ses_1", engine: "opencode" }, true);

		expect(screen.getByLabelText("Send prompt")).toBeDisabled();
	});
});
