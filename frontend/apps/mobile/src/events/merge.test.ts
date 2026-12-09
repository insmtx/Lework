import type { ControlEvent, OverviewNode } from "@lework/api";
import { describe, expect, it } from "vitest";
import {
	applyEvent,
	createOverviewState,
	derivedState,
	isResyncEvent,
	isSessionListEvent,
	RESYNC_EVENT,
} from "./merge";

const base: OverviewNode[] = [
	{
		node_id: "node_1",
		name: "dev-box",
		connected: true,
		sessions: [
			{
				session_id: "ses_1",
				state: "running",
				pending_permissions: 0,
				last_activity: "2026-11-12T00:00:00Z",
			},
		],
	},
];

function asked(id: string, session = "ses_1"): ControlEvent {
	return {
		node_id: "node_1",
		session_id: session,
		seq: 1,
		type: "permission.asked",
		data: { id, action: "bash" },
		time: "2026-11-12T00:01:00Z",
	};
}

function event(overrides: Partial<ControlEvent>): ControlEvent {
	return {
		node_id: "node_1",
		session_id: "ses_1",
		seq: 1,
		type: "message.part.updated",
		time: "2026-11-12T00:01:00Z",
		...overrides,
	};
}

function formEvent(overrides: Partial<ControlEvent>): ControlEvent {
	return {
		node_id: "node_1",
		session_id: "ses_1",
		seq: 1,
		type: "form.created",
		data: { form: { id: "frm_1", sessionID: "ses_1", title: "Questions", fields: [] } },
		time: "2026-11-12T00:02:00Z",
		...overrides,
	};
}

function sessionOf(nodes: OverviewNode[], nodeID = "node_1", sessionID = "ses_1") {
	return nodes.find((n) => n.node_id === nodeID)?.sessions.find((s) => s.session_id === sessionID);
}

describe("applyEvent", () => {
	it("同一权限重复到达只计一次", () => {
		let state = createOverviewState(base);
		state = applyEvent(state, asked("perm_1"));
		state = applyEvent(state, asked("perm_1"));

		const session = sessionOf(state.nodes);
		expect(session?.state).toBe("waiting_permission");
		expect(session?.pending_permissions).toBe(1);
	});

	it("不同权限累加，回复后归零并回到 running", () => {
		let state = createOverviewState(base);
		state = applyEvent(state, asked("perm_1"));
		state = applyEvent(state, asked("perm_2"));
		expect(sessionOf(state.nodes)?.pending_permissions).toBe(2);

		state = applyEvent(state, event({ type: "permission.replied", data: { id: "perm_1" } }));
		expect(sessionOf(state.nodes)?.pending_permissions).toBe(1);
		expect(sessionOf(state.nodes)?.state).toBe("waiting_permission");

		state = applyEvent(state, event({ type: "permission.resolved", data: { id: "perm_2" } }));
		expect(sessionOf(state.nodes)?.pending_permissions).toBe(0);
		expect(sessionOf(state.nodes)?.state).toBe("running");
	});

	it("执行结束进入 idle / error 并清空待审批", () => {
		let state = applyEvent(createOverviewState(base), asked("perm_1"));
		state = applyEvent(state, event({ type: "session.execution.succeeded" }));
		expect(sessionOf(state.nodes)?.state).toBe("idle");
		expect(sessionOf(state.nodes)?.pending_permissions).toBe(0);

		state = applyEvent(state, event({ type: "session.execution.failed" }));
		expect(sessionOf(state.nodes)?.state).toBe("error");
	});

	it("结束后迟到的审批回复或表单取消不把 idle/error 复活成 running", () => {
		let state = applyEvent(createOverviewState(base), asked("perm_1"));
		state = applyEvent(state, event({ type: "session.execution.succeeded" }));
		state = applyEvent(state, event({ type: "permission.replied", data: { id: "perm_1" } }));
		expect(sessionOf(state.nodes)?.state).toBe("idle");

		let failed = applyEvent(createOverviewState(base), formEvent({}));
		failed = applyEvent(failed, event({ type: "session.execution.failed" }));
		failed = applyEvent(
			failed,
			formEvent({ type: "form.cancelled", data: { id: "frm_1", sessionID: "ses_1" } }),
		);
		expect(sessionOf(failed.nodes)?.state).toBe("error");
	});

	it("新一轮执行开始把 idle/error 拉回 running", () => {
		let state = applyEvent(
			createOverviewState(base),
			event({ type: "session.execution.succeeded" }),
		);
		expect(sessionOf(state.nodes)?.state).toBe("idle");

		state = applyEvent(state, event({ type: "session.execution.started" }));
		expect(sessionOf(state.nodes)?.state).toBe("running");

		state = applyEvent(state, event({ type: "session.execution.failed" }));
		state = applyEvent(state, event({ type: "session.execution.started" }));
		expect(sessionOf(state.nodes)?.state).toBe("running");
	});

	it("新会话从 running 开始并可更新标题", () => {
		const state = applyEvent(
			createOverviewState(base),
			event({
				session_id: "ses_2",
				type: "session.created",
				data: { title: "refactor auth" },
			}),
		);
		expect(sessionOf(state.nodes, "node_1", "ses_2")?.state).toBe("running");
		expect(sessionOf(state.nodes, "node_1", "ses_2")?.title).toBe("refactor auth");
	});

	it("会话表单计入 pending_forms 且重复事件只计一次", () => {
		let state = createOverviewState(base);
		state = applyEvent(state, formEvent({}));
		state = applyEvent(state, formEvent({}));
		const session = sessionOf(state.nodes);
		expect(session?.pending_forms).toBe(1);
		expect(session?.state).toBe("waiting_permission");
	});

	it("会话表单回复后扣减，审批仍在时保持等待", () => {
		let state = createOverviewState(base);
		state = applyEvent(state, asked("perm_1"));
		state = applyEvent(state, formEvent({}));
		state = applyEvent(
			state,
			formEvent({
				type: "form.replied",
				data: { id: "frm_1", sessionID: "ses_1" },
			}),
		);
		const session = sessionOf(state.nodes);
		expect(session?.pending_forms).toBe(0);
		expect(session?.pending_permissions).toBe(1);
		expect(session?.state).toBe("waiting_permission");
	});

	it("global 表单只计节点，不产生 global 会话", () => {
		let state = createOverviewState(base);
		state = applyEvent(
			state,
			formEvent({
				session_id: "global",
				data: { form: { id: "frm_2", sessionID: "global", fields: [] } },
			}),
		);
		const node = state.nodes[0];
		expect(node?.pending_forms).toBe(1);
		expect(node?.sessions.some((session) => session.session_id === "global")).toBe(false);
	});

	it("执行结束清空两个计数", () => {
		let state = createOverviewState(base);
		state = applyEvent(state, formEvent({}));
		state = applyEvent(
			state,
			formEvent({
				type: "session.execution.succeeded",
				data: undefined,
			}),
		);
		const session = sessionOf(state.nodes);
		expect(session?.pending_forms).toBe(0);
		expect(session?.pending_permissions).toBe(0);
	});

	it("旧快照缺 pending_forms 时归一为 0", () => {
		const state = createOverviewState([
			{
				node_id: "n",
				name: "n",
				connected: true,
				sessions: [
					{
						session_id: "s",
						state: "running",
						pending_permissions: 0,
						last_activity: "2026-11-12T00:00:00Z",
					},
				],
			},
		] as OverviewNode[]);
		expect(state.nodes[0]?.pending_forms).toBe(0);
		expect(state.nodes[0]?.sessions[0]?.pending_forms).toBe(0);
	});

	it("resync 清空该节点会话但保留节点", () => {
		const state = applyEvent(
			createOverviewState(base),
			event({ type: "agent.resync_required", session_id: undefined }),
		);
		expect(state.nodes).toHaveLength(1);
		expect(state.nodes[0]?.node_id).toBe("node_1");
		expect(state.nodes[0]?.sessions).toHaveLength(0);
	});

	it("isResyncEvent 只认对应节点的 resync", () => {
		const resync = event({ type: "agent.resync_required", session_id: undefined });
		expect(isResyncEvent(resync)).toBe(true);
		expect(isResyncEvent(resync, "node_1")).toBe(true);
		expect(isResyncEvent(resync, "node_2")).toBe(false);
		expect(isResyncEvent(asked("perm_1"))).toBe(false);
	});

	it("session.created 保存 parent_id", () => {
		const state = applyEvent(
			createOverviewState(base),
			event({
				session_id: "ses_child",
				type: "session.created",
				data: { parentID: "ses_1" },
			}),
		);
		expect(sessionOf(state.nodes, "node_1", "ses_child")?.parent_id).toBe("ses_1");
	});

	it("子会话还在跑时父会话不提前 idle", () => {
		let state = applyEvent(
			createOverviewState(base),
			event({ session_id: "ses_child", type: "session.created", data: { parentID: "ses_1" } }),
		);
		state = applyEvent(state, event({ type: "session.execution.succeeded" }));
		expect(sessionOf(state.nodes)?.state).toBe("idle");

		state = applyEvent(
			state,
			event({
				session_id: "ses_child",
				type: "session.execution.started",
				time: "2026-11-12T00:02:00Z",
			}),
		);
		expect(derivedState(state.nodes[0], "ses_1")).toBe("running");
	});

	it("子会话等审批时父会话显示 waiting_permission", () => {
		let state = applyEvent(
			createOverviewState(base),
			event({ session_id: "ses_child", type: "session.created", data: { parentID: "ses_1" } }),
		);
		state = applyEvent(state, event({ type: "session.execution.succeeded" }));
		state = applyEvent(state, asked("perm_1", "ses_child"));

		expect(derivedState(state.nodes[0], "ses_1")).toBe("waiting_permission");
	});

	it("陈旧子会话和子会话失败都不改写父会话", () => {
		let state = createOverviewState([
			{
				node_id: "node_1",
				name: "dev-box",
				connected: true,
				sessions: [
					{
						session_id: "ses_1",
						state: "running",
						pending_permissions: 0,
						last_activity: "2026-11-12T03:00:00Z",
					},
				],
			},
		]);
		// 两小时前就卡住的孤儿子会话不能永久钉住父会话。
		state = applyEvent(
			state,
			event({
				session_id: "ses_stale",
				type: "session.created",
				data: { parentID: "ses_1" },
				time: "2026-11-12T00:00:00Z",
			}),
		);
		state = applyEvent(
			state,
			event({
				session_id: "ses_stale",
				type: "session.execution.started",
				time: "2026-11-12T00:00:00Z",
			}),
		);
		state = applyEvent(
			state,
			event({ type: "session.execution.succeeded", time: "2026-11-12T03:00:00Z" }),
		);
		expect(derivedState(state.nodes[0], "ses_1")).toBe("idle");

		// 子代理失败也不把父会话标成 error。
		state = applyEvent(
			state,
			event({
				session_id: "ses_child",
				type: "session.created",
				data: { parentID: "ses_1" },
				time: "2026-11-12T03:01:00Z",
			}),
		);
		state = applyEvent(
			state,
			event({
				session_id: "ses_child",
				type: "session.execution.failed",
				time: "2026-11-12T03:02:00Z",
			}),
		);
		expect(derivedState(state.nodes[0], "ses_1")).toBe("idle");
	});

	it("不修改输入并按节点/活跃时间排序", () => {
		const input: OverviewNode[] = [
			{ node_id: "node_2", name: "b", connected: false, sessions: [] },
			{
				node_id: "node_1",
				name: "a",
				connected: true,
				sessions: [
					{
						session_id: "old",
						state: "idle",
						pending_permissions: 0,
						last_activity: "2026-11-12T00:00:00Z",
					},
					{
						session_id: "new",
						state: "running",
						pending_permissions: 0,
						last_activity: "2026-11-12T00:02:00Z",
					},
				],
			},
		];
		const snapshot = structuredClone(input);
		const state = applyEvent(
			createOverviewState(input),
			event({ session_id: "new", type: "message.part.updated" }),
		);

		expect(input).toEqual(snapshot);
		expect(state.nodes.map((n) => n.node_id)).toEqual(["node_1", "node_2"]);
		expect(state.nodes[0]?.sessions.map((s) => s.session_id)).toEqual(["new", "old"]);
	});
});

describe("isSessionListEvent", () => {
	it("会话增改删要重拉侧栏列表", () => {
		for (const type of [
			"session.created",
			"session.updated",
			"session.deleted",
			"session.forked",
		]) {
			expect(isSessionListEvent(event({ type }))).toBe(true);
		}
	});

	it("消息、审批与表单事件不改变列表成员", () => {
		for (const type of ["message.part.updated", "permission.asked", "form.created"]) {
			expect(isSessionListEvent(event({ type }))).toBe(false);
		}
	});

	it("重连后的 resync 也要对账列表", () => {
		expect(isSessionListEvent(event({ type: RESYNC_EVENT }))).toBe(true);
	});
});
