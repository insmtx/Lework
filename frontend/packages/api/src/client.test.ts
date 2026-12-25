import { afterEach, describe, expect, it, vi } from "vitest";
import { createApiClient } from "./client";

const fetchMock = vi.fn();

afterEach(() => {
	vi.unstubAllGlobals();
	vi.clearAllMocks();
});

function stubFetch(response: Response | (() => Response)) {
	vi.stubGlobal("fetch", fetchMock);
	fetchMock.mockImplementation(() =>
		Promise.resolve(typeof response === "function" ? response() : response),
	);
}

describe("createApiClient", () => {
	it("按 baseUrl 拼接路径", async () => {
		stubFetch(new Response("[]", { status: 200 }));
		const api = createApiClient({ baseUrl: "https://cp.example:8787" });
		await api.listNodes();
		expect(fetchMock.mock.calls[0]?.[0]).toBe("https://cp.example:8787/api/nodes");
	});

	it("每次请求都重新求值 headers", async () => {
		stubFetch(() => new Response("[]", { status: 200 }));
		let token = "t1";
		const api = createApiClient({ headers: () => ({ Authorization: `Bearer ${token}` }) });
		await api.listNodes();
		token = "t2";
		await api.listNodes();
		const init = fetchMock.mock.calls[1]?.[1] as RequestInit;
		expect(init.headers).toMatchObject({ Authorization: "Bearer t2" });
	});

	it("把非 2xx 的 JSON 错误映射为 ApiError", async () => {
		stubFetch(
			new Response(JSON.stringify({ code: "node_offline", message: "node is offline" }), {
				status: 503,
			}),
		);
		const api = createApiClient();
		await expect(api.listNodes()).rejects.toMatchObject({
			name: "ApiError",
			status: 503,
			code: "node_offline",
			message: "node is offline",
		});
	});

	it("204 返回 null", async () => {
		stubFetch(new Response(null, { status: 204 }));
		const api = createApiClient();
		await expect(api.closePTY("n1", "s1", "p1")).resolves.toBeNull();
	});
});

describe("control plane additions", () => {
	it("getOverview 解包 nodes", async () => {
		stubFetch(
			new Response(
				JSON.stringify({
					nodes: [
						{
							node_id: "node_1",
							name: "dev-box",
							connected: true,
							sessions: [
								{
									session_id: "ses_1",
									state: "waiting_permission",
									pending_permissions: 1,
									last_activity: "2026-11-12T00:00:00Z",
								},
							],
						},
					],
				}),
				{ status: 200 },
			),
		);
		const api = createApiClient({ baseUrl: "https://cp" });
		const nodes = await api.getOverview();
		expect(fetchMock.mock.calls[0]?.[0]).toBe("https://cp/api/overview");
		expect(nodes).toHaveLength(1);
		expect(nodes[0]?.sessions[0]?.state).toBe("waiting_permission");
	});

	it("listPendingPermissions 归一化 agent 快照并编码路径", async () => {
		stubFetch(
			new Response(
				JSON.stringify([
					{ id: "perm_1", sessionID: "ses 1", action: "bash", resources: ["rm -rf"] },
				]),
				{ status: 200 },
			),
		);
		const api = createApiClient();
		const permissions = await api.listPendingPermissions("node/1", "ses 1");
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/sessions/node%2F1/ses%201/permissions");
		expect(permissions).toEqual([
			{
				id: "perm_1",
				session_id: "ses 1",
				action: "bash",
				resources: ["rm -rf"],
				message: undefined,
			},
		]);
	});

	it("listMessages 透传分页游标并返回整页", async () => {
		stubFetch(
			new Response(JSON.stringify({ messages: [{ id: "m1" }], next: "older" }), { status: 200 }),
		);
		const api = createApiClient();
		const page = await api.listMessages("n1", "s1", "cursor 1", 50);
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"/api/sessions/n1/s1/messages?cursor=cursor+1&limit=50",
		);
		expect(page.next).toBe("older");
	});

	it("listMessages 兼容老控制面的数组响应", async () => {
		stubFetch(new Response(JSON.stringify([{ id: "m1" }]), { status: 200 }));
		const api = createApiClient();
		const page = await api.listMessages("n1", "s1");
		expect(page.messages).toEqual([{ id: "m1" }]);
	});

	it("listChildSessions 按父会话查询并带目录", async () => {
		stubFetch(new Response(JSON.stringify([{ id: "ses_child" }]), { status: 200 }));
		const api = createApiClient();
		const children = await api.listChildSessions("n1", "ses_parent", "/work/a b");
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"/api/sessions/n1/ses_parent/children?directory=%2Fwork%2Fa+b",
		);
		expect(children).toEqual([{ id: "ses_child" }]);
	});

	it("listChildSessions 省略空目录", async () => {
		stubFetch(new Response("[]", { status: 200 }));
		const api = createApiClient();
		await api.listChildSessions("n1", "ses_parent");
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/sessions/n1/ses_parent/children");
	});

	it("getNodeHealth 把导出字段转成小写形状", async () => {
		stubFetch(
			new Response(
				JSON.stringify({ Running: true, Mode: "managed", BaseURL: "http://127.0.0.1:4096" }),
				{
					status: 200,
				},
			),
		);
		const api = createApiClient();
		const health = await api.getNodeHealth("node/1");
		expect(health).toEqual({
			running: true,
			mode: "managed",
			base_url: "http://127.0.0.1:4096",
		});
	});

	it("listPermissions 直接返回 agent 快照数组", async () => {
		stubFetch(
			new Response(JSON.stringify([{ id: "perm_1", sessionID: "s1", action: "bash" }]), {
				status: 200,
			}),
		);
		const api = createApiClient();
		const permissions = await api.listPermissions("n1", "s1");
		expect(permissions[0]?.sessionID).toBe("s1");
	});

	it("registerDevice 提交 snake_case 并返回设备", async () => {
		stubFetch(new Response(JSON.stringify({ id: "device_1" }), { status: 201 }));
		const api = createApiClient();
		const device = await api.registerDevice({
			name: "pixel",
			platform: "android",
			push_token: "tok",
		});
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/devices");
		expect(init.method).toBe("POST");
		expect(JSON.parse(String(init.body))).toEqual({
			name: "pixel",
			platform: "android",
			push_token: "tok",
		});
		expect(device.id).toBe("device_1");
	});

	it("listDevices 与 deleteDevice", async () => {
		stubFetch(() => new Response(JSON.stringify([{ id: "device_1" }]), { status: 200 }));
		const api = createApiClient();
		expect(await api.listDevices()).toHaveLength(1);

		stubFetch(new Response(null, { status: 204 }));
		await expect(api.deleteDevice("device/1")).resolves.toBeNull();
		expect(fetchMock.mock.calls[1]?.[0]).toBe("/api/devices/device%2F1");
	});
});

describe("project aggregation", () => {
	it("listProjects 解包 projects 信封", async () => {
		stubFetch(
			new Response(
				JSON.stringify({
					projects: [
						{
							key: "abc",
							id: "abc",
							canonical: "/w/repo",
							nodes: [{ node_id: "n1", online: true, last_seen: "2026-11-12T00:00:00Z" }],
							last_seen: "2026-11-12T00:00:00Z",
						},
					],
				}),
				{ status: 200 },
			),
		);
		const api = createApiClient();
		const projects = await api.listProjects();
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/projects");
		expect(projects).toHaveLength(1);
		expect(projects[0]?.key).toBe("abc");
	});

	it("listProjects 缺少信封时返回空数组", async () => {
		stubFetch(new Response(JSON.stringify({}), { status: 200 }));
		const api = createApiClient();
		await expect(api.listProjects()).resolves.toEqual([]);
	});

	it("createProject 提交名字并返回 canonical", async () => {
		stubFetch(new Response(JSON.stringify({ canonical: "/w/新项目" }), { status: 200 }));
		const api = createApiClient();
		await expect(api.createProject("node 1", "新项目")).resolves.toEqual({
			canonical: "/w/新项目",
		});
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/nodes/node%201/projects");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("POST");
		expect(JSON.parse(String(init.body))).toEqual({ name: "新项目" });
	});

	it("routeTask 提交 node_id/directory/text 并返回判断", async () => {
		stubFetch(
			new Response(
				JSON.stringify({ target: "project", directory: "/w/billing", name: "billing" }),
				{
					status: 200,
				},
			),
		);
		const api = createApiClient();
		await expect(api.routeTask("node 1", "/w", "补退款接口")).resolves.toEqual({
			target: "project",
			directory: "/w/billing",
			name: "billing",
		});
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/tasks/route");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("POST");
		expect(JSON.parse(String(init.body))).toEqual({
			node_id: "node 1",
			directory: "/w",
			text: "补退款接口",
		});
	});

	it("setProjectPrimaryNode 编码含冒号与斜杠的 key", async () => {
		stubFetch(new Response(null, { status: 204 }));
		const api = createApiClient();
		await api.setProjectPrimaryNode("global:/w/repo", "n1");
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/projects/global%3A%2Fw%2Frepo/primary-node");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("PUT");
		expect(JSON.parse(String(init.body))).toEqual({ node_id: "n1" });
	});

	it("setProjectArchived 编码项目 key 并提交归档标记", async () => {
		stubFetch(new Response(null, { status: 204 }));
		const api = createApiClient();
		await api.setProjectArchived("global:/w/repo", true);
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/projects/global%3A%2Fw%2Frepo/archived");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("PUT");
		expect(JSON.parse(String(init.body))).toEqual({ archived: true });
	});

	it("getPreferences 返回 values 映射", async () => {
		stubFetch(
			new Response(JSON.stringify({ values: { "inbox.dir.n1": "/w/inbox" } }), { status: 200 }),
		);
		const api = createApiClient();
		await expect(api.getPreferences()).resolves.toEqual({ "inbox.dir.n1": "/w/inbox" });
	});

	it("setPreference 编码 key 并提交 value", async () => {
		stubFetch(new Response(null, { status: 204 }));
		const api = createApiClient();
		await api.setPreference("inbox.dir.n 1", "/w/inbox");
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/preferences/inbox.dir.n%201");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(JSON.parse(String(init.body))).toEqual({ value: "/w/inbox" });
	});
});

describe("认证、认领与移除节点", () => {
	it("login 提交 email/password 并返回会话令牌", async () => {
		stubFetch(
			new Response(JSON.stringify({ user: { id: "u1", email: "a@example.com" }, token: "sess" }), {
				status: 200,
			}),
		);
		const api = createApiClient({ baseUrl: "http://box:8787" });
		const body = await api.login("a@example.com", "password123");

		expect(String(fetchMock.mock.calls[0]?.[0])).toBe("http://box:8787/api/auth/login");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("POST");
		expect(JSON.parse(String(init.body))).toEqual({
			email: "a@example.com",
			password: "password123",
		});
		expect(body.token).toBe("sess");
	});

	it("getAuthMethods 不带鉴权头", async () => {
		stubFetch(
			new Response(JSON.stringify({ initialized: true, registration_mode: "open" }), {
				status: 200,
			}),
		);
		await createApiClient({ baseUrl: "http://box:8787" }).getAuthMethods();
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.headers).not.toMatchObject({ Authorization: expect.anything() });
	});

	it("claimPreview / claimConfirm 使用 /api/claim/{code}", async () => {
		// 两次请求各要一个 Response：body 只能读一次，复用同一个实例会报
		// "Body has already been read"。
		stubFetch(
			() => new Response(JSON.stringify({ code: "AB234", node_name: "box" }), { status: 200 }),
		);
		const api = createApiClient({ baseUrl: "http://box:8787" });
		await api.claimPreview("ab234");
		expect(String(fetchMock.mock.calls[0]?.[0])).toBe("http://box:8787/api/claim/ab234");
		await api.claimConfirm("ab234");
		const init = fetchMock.mock.calls[1]?.[1] as RequestInit;
		expect(init.method).toBe("POST");
	});

	it("deleteNode 发 DELETE 并接受 204", async () => {
		stubFetch(new Response(null, { status: 204 }));
		await expect(
			createApiClient({ baseUrl: "http://box:8787" }).deleteNode("node_1"),
		).resolves.toBeNull();
		expect(String(fetchMock.mock.calls[0]?.[0])).toBe("http://box:8787/api/nodes/node_1");
		expect((fetchMock.mock.calls[0]?.[1] as RequestInit).method).toBe("DELETE");
	});

	it("renameNode 用 PATCH 提交展示名", async () => {
		stubFetch(new Response(JSON.stringify({ id: "node_1", name: "客厅的电脑" }), { status: 200 }));
		const view = await createApiClient({ baseUrl: "http://box:8787" }).renameNode(
			"node 1",
			"客厅的电脑",
		);

		expect(String(fetchMock.mock.calls[0]?.[0])).toBe("http://box:8787/api/nodes/node%201");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("PATCH");
		expect(JSON.parse(String(init.body))).toEqual({ name: "客厅的电脑" });
		expect(view.name).toBe("客厅的电脑");
	});

	it("setNodeColor 用 PATCH 提交颜色", async () => {
		stubFetch(new Response(JSON.stringify({ id: "node_1", color: "blue" }), { status: 200 }));
		const view = await createApiClient({ baseUrl: "http://box:8787" }).setNodeColor(
			"node 1",
			"blue",
		);

		expect(String(fetchMock.mock.calls[0]?.[0])).toBe("http://box:8787/api/nodes/node%201");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("PATCH");
		expect(JSON.parse(String(init.body))).toEqual({ color: "blue" });
		expect(view.color).toBe("blue");
	});

	it("createClaim 提交节点名并返回短期码", async () => {
		stubFetch(
			new Response(JSON.stringify({ code: "AB234", node_name: "box", expires_at: "t" }), {
				status: 200,
			}),
		);
		const claim = await createApiClient({ baseUrl: "http://box:8787" }).createClaim("box");

		expect(String(fetchMock.mock.calls[0]?.[0])).toBe("http://box:8787/api/node-claims");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("POST");
		expect(JSON.parse(String(init.body))).toEqual({ node_name: "box" });
		expect(claim.code).toBe("AB234");
	});

	it("createClaim 省略节点名时提交空串而不是 undefined", async () => {
		stubFetch(new Response(JSON.stringify({ code: "AB234" }), { status: 200 }));
		await createApiClient().createClaim();
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(JSON.parse(String(init.body))).toEqual({ node_name: "" });
	});

	it("getNode 与 getNodeProjects 走节点子路径", async () => {
		// 两个请求各要一个 Response，否则第二次会撞上 body 已被读取。
		stubFetch(
			() =>
				new Response(
					JSON.stringify({
						id: "node 1",
						projects: [{ id: "p1", canonical: "/w/repo", vcs: "git" }],
					}),
					{ status: 200 },
				),
		);
		const api = createApiClient({ baseUrl: "http://box:8787" });
		await api.getNode("node 1");
		expect(String(fetchMock.mock.calls[0]?.[0])).toBe("http://box:8787/api/nodes/node%201");

		await expect(api.getNodeProjects("node 1")).resolves.toEqual([
			{ id: "p1", canonical: "/w/repo", vcs: "git" },
		]);
		expect(String(fetchMock.mock.calls[1]?.[0])).toBe(
			"http://box:8787/api/nodes/node%201/projects",
		);
	});

	it("getNodeProjects 缺省 projects 时返回空数组", async () => {
		stubFetch(new Response(JSON.stringify({}), { status: 200 }));
		await expect(createApiClient().getNodeProjects("n1")).resolves.toEqual([]);
	});

	it("401 触发 onUnauthorized 钩子并照常抛错", async () => {
		stubFetch(new Response(JSON.stringify({ code: "unauthorized" }), { status: 401 }));
		const onUnauthorized = vi.fn();
		const api = createApiClient({ baseUrl: "http://box:8787", onUnauthorized });
		await expect(api.listNodes()).rejects.toMatchObject({ status: 401 });
		expect(onUnauthorized).toHaveBeenCalledTimes(1);
	});

	it("鉴权探测与登录接口的 401 不算会话过期，不触发 onUnauthorized", async () => {
		stubFetch(() => new Response(JSON.stringify({ code: "unauthorized" }), { status: 401 }));
		const onUnauthorized = vi.fn();
		const api = createApiClient({ baseUrl: "http://box:8787", onUnauthorized });

		await expect(api.me()).rejects.toMatchObject({ status: 401 });
		await expect(api.login("a@b.c", "pw")).rejects.toMatchObject({ status: 401 });
		expect(onUnauthorized).not.toHaveBeenCalled();

		// 其他接口的 401 仍然是「会话中途过期」，必须通知。
		await expect(api.listNodes()).rejects.toMatchObject({ status: 401 });
		expect(onUnauthorized).toHaveBeenCalledTimes(1);
	});
});

describe("表单客户端", () => {
	it("listPendingForms 归一化 session_id 与字段数组", async () => {
		stubFetch(
			new Response(
				JSON.stringify([
					{
						id: "frm_1",
						sessionID: "ses_1",
						title: "Questions",
						fields: [{ key: "q0", type: "string" }],
					},
				]),
				{ status: 200 },
			),
		);
		const api = createApiClient({ baseUrl: "https://cp" });
		const forms = await api.listPendingForms("node/1", "ses 1");
		expect(fetchMock.mock.calls[0]?.[0]).toBe("https://cp/api/sessions/node%2F1/ses%201/forms");
		expect(forms[0]?.session_id).toBe("ses_1");
		expect(forms[0]?.fields).toHaveLength(1);
	});

	it("replyForm 发送 answer", async () => {
		stubFetch(new Response("null", { status: 200 }));
		const api = createApiClient({ baseUrl: "https://cp" });
		await api.replyForm("n1", "s1", "frm 1", { q0: "a", q1: ["a", "b"] });
		expect(fetchMock.mock.calls[0]?.[0]).toBe("https://cp/api/sessions/n1/s1/forms/frm%201/reply");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(JSON.parse(String(init.body))).toEqual({ answer: { q0: "a", q1: ["a", "b"] } });
	});

	it("listNodeForms 带 directory query", async () => {
		stubFetch(new Response("[]", { status: 200 }));
		const api = createApiClient({ baseUrl: "https://cp" });
		await api.listNodeForms("n1", "/work/foo");
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"https://cp/api/nodes/n1/forms?directory=%2Fwork%2Ffoo",
		);
	});

	it("replyNodeForm 固定提交 global 目录参数", async () => {
		stubFetch(new Response("null", { status: 200 }));
		const api = createApiClient({ baseUrl: "https://cp" });
		await api.replyNodeForm("n1", "frm_1", "/work/foo", { q0: true });
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(JSON.parse(String(init.body))).toEqual({
			directory: "/work/foo",
			answer: { q0: true },
		});
	});
});

describe("引擎", () => {
	it("createSession 带 engine 时提交，省略时不带该键", async () => {
		stubFetch(() => new Response(JSON.stringify({ id: "ses_1" }), { status: 200 }));
		const api = createApiClient();
		await api.createSession("n1", "/w/repo", "codex");
		const withEngine = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/sessions");
		expect(JSON.parse(String(withEngine.body))).toEqual({
			node_id: "n1",
			directory: "/w/repo",
			engine: "codex",
		});

		await api.createSession("n1", "/w/repo");
		const withoutEngine = fetchMock.mock.calls[1]?.[1] as RequestInit;
		expect(JSON.parse(String(withoutEngine.body))).not.toHaveProperty("engine");
	});

	it("getNodeEngines 请求 /engines 并原样返回 lowercase 映射", async () => {
		stubFetch(
			new Response(
				JSON.stringify({
					codex: { running: true, mode: "managed", base_url: "http://127.0.0.1:4097" },
					opencode: { running: false, mode: "managed", error: "not started" },
				}),
				{ status: 200 },
			),
		);
		const api = createApiClient();
		const engines = await api.getNodeEngines("n1");
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/nodes/n1/engines");
		expect(engines).toEqual({
			codex: { running: true, mode: "managed", base_url: "http://127.0.0.1:4097" },
			opencode: { running: false, mode: "managed", error: "not started" },
		});
	});

	it("start/restart/stopEngine 请求对应的动作路径", async () => {
		stubFetch(
			() => new Response(JSON.stringify({ running: true, mode: "managed" }), { status: 200 }),
		);
		const api = createApiClient();
		await api.startEngine("n1", "codex");
		await api.restartEngine("n1", "codex");
		await api.stopEngine("n1", "codex");
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/nodes/n1/engines/codex/start");
		expect(fetchMock.mock.calls[1]?.[0]).toBe("/api/nodes/n1/engines/codex/restart");
		expect(fetchMock.mock.calls[2]?.[0]).toBe("/api/nodes/n1/engines/codex/stop");
		for (const call of fetchMock.mock.calls) {
			expect((call[1] as RequestInit).method).toBe("POST");
		}
	});

	it("引擎名会 URL 编码", async () => {
		stubFetch(() => new Response("null", { status: 200 }));
		const api = createApiClient();
		await api.startEngine("n1", "codex/legacy v2");
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/nodes/n1/engines/codex%2Flegacy%20v2/start");
	});
});

describe("schedules", () => {
	it("listSchedules 请求 /api/schedules", async () => {
		stubFetch(new Response(JSON.stringify([{ id: "sch_1" }]), { status: 200 }));
		const api = createApiClient();
		await expect(api.listSchedules()).resolves.toHaveLength(1);
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/schedules");
	});

	it("createSchedule 提交完整输入", async () => {
		stubFetch(new Response(JSON.stringify({ id: "sch_1" }), { status: 200 }));
		const api = createApiClient();
		await api.createSchedule({
			project_key: "p1",
			name: "日记检查",
			instruction: "检查今天日记",
			timezone: "Asia/Shanghai",
			cadence: "daily",
			days_of_week: [],
			hour: 21,
			minute: 0,
			interval_minutes: 0,
			notify_mode: "always",
			notify_keyword: "",
		});
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/schedules");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("POST");
		expect(JSON.parse(String(init.body))).toMatchObject({ project_key: "p1", hour: 21 });
	});

	it("updateSchedule 编码 id 且只提交补丁字段", async () => {
		stubFetch(new Response(JSON.stringify({ id: "sch_1", hour: 22 }), { status: 200 }));
		const api = createApiClient();
		const updated = await api.updateSchedule("sch/1", { hour: 22, enabled: false });
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/schedules/sch%2F1");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("PATCH");
		expect(JSON.parse(String(init.body))).toEqual({ hour: 22, enabled: false });
		expect(updated.hour).toBe(22);
	});

	it("deleteSchedule 编码 id 并发 DELETE", async () => {
		stubFetch(new Response(null, { status: 204 }));
		const api = createApiClient();
		await expect(api.deleteSchedule("sch/1")).resolves.toBeNull();
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/schedules/sch%2F1");
		expect((fetchMock.mock.calls[0]?.[1] as RequestInit).method).toBe("DELETE");
	});

	it("runSchedule 编码 id 并返回 run", async () => {
		stubFetch(
			new Response(JSON.stringify({ status: "sent", at: "2026-11-30T13:00:00Z" }), {
				status: 200,
			}),
		);
		const api = createApiClient();
		await expect(api.runSchedule("sch_1")).resolves.toMatchObject({ status: "sent" });
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/schedules/sch_1/run");
		expect((fetchMock.mock.calls[0]?.[1] as RequestInit).method).toBe("POST");
	});
});

describe("uploadFile", () => {
	it("用 multipart 且不设置 JSON Content-Type", async () => {
		stubFetch(new Response(JSON.stringify({ path: "a.txt", size: 3 }), { status: 200 }));
		const api = createApiClient();
		const form = new FormData();
		form.append("file", new Blob(["abc"]), "a.txt");
		await expect(api.uploadFile("n1", "/w/repo", form)).resolves.toEqual({
			path: "a.txt",
			size: 3,
		});
		expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/nodes/n1/files/upload?directory=%2Fw%2Frepo");
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.headers).not.toHaveProperty("Content-Type");
	});
});

describe("fileDownloadUrl", () => {
	it("拼出绝对下载地址并编码参数", () => {
		const api = createApiClient({ baseUrl: "https://cp.example:8787" });
		const params = new URLSearchParams({ directory: "/repo", path: "a b/c.md" });
		expect(api.fileDownloadUrl("n 1", "/repo", "a b/c.md")).toBe(
			`https://cp.example:8787/api/nodes/n%201/files/download?${params.toString()}`,
		);
	});

	it("同源部署不带前缀", () => {
		const api = createApiClient();
		expect(api.fileDownloadUrl("n1", "/repo", "a.md")).toBe(
			"/api/nodes/n1/files/download?directory=%2Frepo&path=a.md",
		);
	});
});

describe("技能与命令目录", () => {
	it("listCatalog 带目录 query", async () => {
		stubFetch(new Response(JSON.stringify({ skills: [], commands: [] }), { status: 200 }));
		const api = createApiClient({ baseUrl: "https://cp.example" });
		await api.listCatalog("n1", "/work");
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"https://cp.example/api/nodes/n1/catalog?directory=%2Fwork",
		);
	});

	it("命令管理方法编码路径与 query，保存体不带 name", async () => {
		stubFetch(new Response(JSON.stringify({ commands: [] }), { status: 200 }));
		const api = createApiClient({ baseUrl: "https://cp.example" });
		await api.listNodeCommands("n1", { engine: "pi", scope: "project", directory: "/work" });
		expect(fetchMock.mock.calls[0]?.[0]).toBe(
			"https://cp.example/api/nodes/n1/commands?engine=pi&scope=project&directory=%2Fwork",
		);

		stubFetch(new Response("null", { status: 200 }));
		await api.saveNodeCommand("n1", {
			engine: "opencode",
			scope: "global",
			name: "fix it",
			description: "Fix",
			prompt: "Body",
			overwrite: true,
		});
		const [saveUrl, saveInit] = fetchMock.mock.calls[1] ?? [];
		expect(saveUrl).toBe("https://cp.example/api/nodes/n1/commands/fix%20it");
		expect((saveInit as RequestInit).method).toBe("PUT");
		expect(JSON.parse((saveInit as RequestInit).body as string)).toEqual({
			engine: "opencode",
			scope: "global",
			description: "Fix",
			prompt: "Body",
			overwrite: true,
		});

		stubFetch(new Response("null", { status: 200 }));
		await api.deleteNodeCommand("n1", {
			engine: "codex",
			scope: "global",
			name: "explain",
		});
		expect(fetchMock.mock.calls[2]?.[0]).toBe(
			"https://cp.example/api/nodes/n1/commands/explain?engine=codex&scope=global",
		);
	});

	it("sendCommand 提交 name 与 text", async () => {
		stubFetch(new Response("null", { status: 200 }));
		const api = createApiClient({ baseUrl: "https://cp.example" });
		await api.sendCommand("n1", "s1", "review", "HEAD");
		const [url, init] = fetchMock.mock.calls[0] ?? [];
		expect(url).toBe("https://cp.example/api/sessions/n1/s1/command");
		expect(JSON.parse((init as RequestInit).body as string)).toEqual({
			name: "review",
			text: "HEAD",
		});
	});

	it("sendPrompt 带上技能引用", async () => {
		stubFetch(new Response(JSON.stringify("receipt"), { status: 200 }));
		const api = createApiClient({ baseUrl: "https://cp.example" });
		await api.sendPrompt("n1", "s1", "@brainstorming 你好", "k1", [{ id: "brainstorming" }]);
		const [url, init] = fetchMock.mock.calls[0] ?? [];
		expect(url).toBe("https://cp.example/api/sessions/n1/s1/prompt");
		expect(JSON.parse((init as RequestInit).body as string)).toEqual({
			text: "@brainstorming 你好",
			idempotency_key: "k1",
			skills: [{ id: "brainstorming" }],
		});
	});

	it("sendPrompt 没有技能时保持旧请求体", async () => {
		stubFetch(new Response(JSON.stringify("receipt"), { status: 200 }));
		const api = createApiClient({ baseUrl: "https://cp.example" });
		await api.sendPrompt("n1", "s1", "你好", "k1");
		const [, init] = fetchMock.mock.calls[0] ?? [];
		expect(JSON.parse((init as RequestInit).body as string)).toEqual({
			text: "你好",
			idempotency_key: "k1",
		});
	});
});

describe("节点模型配置", () => {
	const snapshot = {
		service: {
			running: true,
			mode: "managed",
			overlayActive: true,
			managedConfig: true,
			attachOnly: false,
		},
		default: { providerID: "p", modelID: "m" },
		providers: [{ id: "p", name: "P", activation: "auto", managed: true, hasKey: true }],
		models: [{ id: "p/m", providerID: "p", name: "M" }],
		credentials: [{ id: "c1", integrationID: "p", label: "lework", active: true }],
		integrations: [{ id: "deepseek", name: "DeepSeek" }],
	};

	it("getNodeModelConfig 读取快照", async () => {
		stubFetch(new Response(JSON.stringify(snapshot), { status: 200 }));
		const got = await createApiClient({ baseUrl: "http://box:8787" }).getNodeModelConfig("n 1");

		expect(String(fetchMock.mock.calls[0]?.[0])).toBe(
			"http://box:8787/api/nodes/n%201/model-config",
		);
		expect(got.providers[0]?.id).toBe("p");
	});

	it("setNodeDefaultModel 支持清除默认模型", async () => {
		stubFetch(new Response(JSON.stringify(snapshot), { status: 200 }));
		await createApiClient().setNodeDefaultModel("n1", null);

		const [url, init] = fetchMock.mock.calls[0]!;
		expect(url).toBe("/api/nodes/n1/model-config/default");
		expect((init as RequestInit).method).toBe("PUT");
		expect(JSON.parse(String((init as RequestInit).body))).toEqual({ model: null });
	});

	it("saveNodeProvider 编码路径并提交 snake_case", async () => {
		stubFetch(new Response(JSON.stringify(snapshot), { status: 200 }));
		await createApiClient().saveNodeProvider("n1", "my proxy", {
			name: "Proxy",
			baseURL: "https://x/v1",
			modelID: "m",
			modelName: "M",
			key: "sk-x",
		});

		const [url, init] = fetchMock.mock.calls[0]!;
		expect(url).toBe("/api/nodes/n1/model-config/providers/my%20proxy");
		expect((init as RequestInit).method).toBe("PUT");
		expect(JSON.parse(String((init as RequestInit).body))).toEqual({
			name: "Proxy",
			base_url: "https://x/v1",
			model_id: "m",
			model_name: "M",
			key: "sk-x",
		});
	});

	it("deleteNodeProvider 用 DELETE", async () => {
		stubFetch(new Response(JSON.stringify(snapshot), { status: 200 }));
		await createApiClient().deleteNodeProvider("n1", "p");

		const [url, init] = fetchMock.mock.calls[0]!;
		expect(url).toBe("/api/nodes/n1/model-config/providers/p");
		expect((init as RequestInit).method).toBe("DELETE");
	});

	it("saveNodeCredential 提交 provider_id 与 key", async () => {
		stubFetch(new Response(JSON.stringify(snapshot), { status: 200 }));
		await createApiClient().saveNodeCredential("n1", "deepseek", "sk-x");

		const [url, init] = fetchMock.mock.calls[0]!;
		expect(url).toBe("/api/nodes/n1/model-config/credentials");
		expect((init as RequestInit).method).toBe("POST");
		expect(JSON.parse(String((init as RequestInit).body))).toEqual({
			provider_id: "deepseek",
			key: "sk-x",
		});
	});

	it("deleteNodeCredential 对 credential id 编码", async () => {
		stubFetch(new Response(JSON.stringify(snapshot), { status: 200 }));
		await createApiClient().deleteNodeCredential("n1", "cred/1");

		const [url, init] = fetchMock.mock.calls[0]!;
		expect(url).toBe("/api/nodes/n1/model-config/credentials/cred%2F1");
		expect((init as RequestInit).method).toBe("DELETE");
	});
});

describe("usage endpoints", () => {
	it("encodes filters and drops empty ones", async () => {
		stubFetch(new Response("{}", { status: 200 }));
		const api = createApiClient({ baseUrl: "https://cp.example" });
		await api.getUsageSummary({
			from: "2026-12-06T00:00:00Z",
			to: "2026-12-14T00:00:00Z",
			group_by: "day",
			node: "",
			include_copied: false,
		});
		const path = fetchMock.mock.calls[0]?.[0] as string;
		expect(path).toContain("from=2026-12-06T00%3A00%3A00Z");
		expect(path).toContain("group_by=day");
		expect(path).toContain("include_copied=false");
		expect(path).not.toContain("node=");
	});

	it("sessions 的分页与过滤共用一个查询串", async () => {
		stubFetch(new Response("{}", { status: 200 }));
		const api = createApiClient({ baseUrl: "https://cp.example" });
		await api.listUsageSessions({
			from: "2026-12-06T00:00:00Z",
			to: "2026-12-14T00:00:00Z",
			tz: "Asia/Shanghai",
			limit: 50,
			order: "activity",
		});
		const path = fetchMock.mock.calls[0]?.[0] as string;
		expect(path).toContain("tz=Asia%2FShanghai");
		expect(path).toContain("limit=50");
		expect(path).toContain("order=activity");
		// 第二个 ? 会把 tz 变成 "Asia/Shanghai?limit=..."，服务端报 unknown time zone。
		expect(path.match(/\?/g)).toHaveLength(1);
	});

	it("sends verification input as JSON", async () => {
		stubFetch(new Response("{}", { status: 200 }));
		const api = createApiClient();
		await api.verifyUsage({ node_id: "n1", session_id: "s1", repair: true });
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
		expect(init.method).toBe("POST");
		expect(JSON.parse(String(init.body))).toEqual({
			node_id: "n1",
			session_id: "s1",
			repair: true,
		});
	});
});

describe("session queue", () => {
	it("队列接口使用会话路径并携带入队参数", async () => {
		stubFetch(
			() =>
				new Response(JSON.stringify({ id: "q1", text: "hi", status: "pending" }), { status: 200 }),
		);
		const api = createApiClient();
		await api.listSessionQueue("n 1", "s/2");
		await api.enqueueSessionPrompt("n 1", "s/2", {
			text: "hi",
			directory: "/w",
			command_name: "review",
		});
		await api.cancelQueuedPrompt("n 1", "s/2", "q/1");
		await api.sendQueuedPromptNow("n 1", "s/2", "q/1");
		expect(fetchMock.mock.calls.map((call) => call[0])).toEqual([
			"/api/sessions/n%201/s%2F2/queue",
			"/api/sessions/n%201/s%2F2/queue",
			"/api/sessions/n%201/s%2F2/queue/q%2F1",
			"/api/sessions/n%201/s%2F2/queue/q%2F1/send",
		]);
		const enqueueInit = fetchMock.mock.calls[1]?.[1] as RequestInit;
		expect(JSON.parse(String(enqueueInit.body))).toEqual({
			text: "hi",
			directory: "/w",
			command_name: "review",
		});
	});
});
