import type {
	AuthMethods,
	AuthResponse,
	AuthUser,
	Catalog,
	ClaimCode,
	ClaimPreview,
	CommandScope,
	Device,
	DeviceRegistration,
	Engine,
	FileDiff,
	FileInfo,
	FileReadResult,
	FormAnswerValue,
	FormField,
	InterruptResult,
	Message,
	MessagePage,
	ModelCatalog,
	ModelRef,
	NodeCommand,
	NodeEngineStatus,
	NodeHealth,
	NodeModelConfig,
	NodeProject,
	NodeProviderInput,
	NodeView,
	OverviewNode,
	PendingForm,
	PendingPermission,
	PermissionRequest,
	PersistentTerminal,
	ProjectCreateResult,
	ProjectSummary,
	PromptSkill,
	QueuedPrompt,
	QueuePromptInput,
	SaveNodeCommandInput,
	Schedule,
	ScheduleInput,
	SchedulePatch,
	ScheduleRun,
	Session,
	TaskRouteDecision,
	UploadedFile,
	UsageQuery,
	UsageSessionDetail,
	UsageSessionList,
	UsageSessionsQuery,
	UsageStatus,
	UsageSummary,
	UsageTurnsPage,
	UsageVerifyReport,
} from "./types";

/**
 * RequestContext 描述一次请求落在哪个控制面、带什么凭据。
 *
 * baseUrl 为空表示同源（浏览器内嵌场景）；移动端传绝对地址。
 * headers 允许传函数，因为设备令牌可能在运行期刷新，逐个请求求值
 * 才能保证拿到最新值。
 */
export interface RequestContext {
	baseUrl?: string;
	headers?: Record<string, string> | (() => Record<string, string>);
	/**
	 * 401 钩子：会话过期时调用方需要清本地登录态并回登录页。
	 * 放在请求层而不是每个调用点，是因为任何一个接口都可能先撞上过期。
	 */
	onUnauthorized?: (error: ApiError) => void;
}

export class ApiError extends Error {
	readonly code: string;
	readonly status: number;

	constructor(status: number, code: string, message: string) {
		super(message);
		this.name = "ApiError";
		this.status = status;
		this.code = code;
	}
}

export interface ApiClient {
	getAuthMethods(): Promise<AuthMethods>;
	login(email: string, password: string): Promise<AuthResponse>;
	register(email: string, password: string): Promise<AuthResponse>;
	logout(): Promise<unknown>;
	changePassword(currentPassword: string, newPassword: string): Promise<unknown>;
	me(): Promise<{ kind: string; role: string; user: AuthUser | null }>;
	claimPreview(code: string): Promise<ClaimPreview>;
	claimConfirm(code: string): Promise<NodeView>;
	createClaim(nodeName?: string): Promise<ClaimCode>;
	deleteNode(node: string): Promise<unknown>;
	renameNode(node: string, name: string): Promise<NodeView>;
	setNodeColor(node: string, color: string): Promise<NodeView>;
	listNodes(): Promise<NodeView[]>;
	getNode(node: string): Promise<NodeView>;
	getNodeProjects(node: string): Promise<NodeProject[]>;
	getNodeHealth(node: string): Promise<NodeHealth>;
	getNodeEngines(node: string): Promise<Record<string, NodeEngineStatus>>;
	startEngine(node: string, engine: string): Promise<NodeEngineStatus>;
	restartEngine(node: string, engine: string): Promise<unknown>;
	stopEngine(node: string, engine: string): Promise<unknown>;
	startOpenCode(node: string): Promise<unknown>;
	restartOpenCode(node: string): Promise<unknown>;
	stopOpenCode(node: string): Promise<unknown>;
	getNodeModelConfig(node: string): Promise<NodeModelConfig>;
	setNodeDefaultModel(node: string, model: string | null): Promise<NodeModelConfig>;
	saveNodeProvider(
		node: string,
		providerID: string,
		input: NodeProviderInput,
	): Promise<NodeModelConfig>;
	deleteNodeProvider(node: string, providerID: string): Promise<NodeModelConfig>;
	saveNodeCredential(node: string, providerID: string, key: string): Promise<NodeModelConfig>;
	deleteNodeCredential(node: string, credentialID: string): Promise<NodeModelConfig>;
	listSessions(node: string, directory?: string): Promise<Session[]>;
	listChildSessions(node: string, session: string, directory?: string): Promise<Session[]>;
	createSession(
		node: string,
		directory: string,
		engine?: "opencode" | "dsh" | "pi" | "codex",
		model?: ModelRef | null,
	): Promise<Session>;
	renameSession(node: string, session: string, title: string): Promise<unknown>;
	deleteSession(node: string, session: string): Promise<unknown>;
	forkSession(node: string, session: string, before?: string): Promise<Session>;
	listMessages(
		node: string,
		session: string,
		cursor?: string,
		limit?: number,
	): Promise<MessagePage>;
	sendPrompt(
		node: string,
		session: string,
		text: string,
		idempotencyKey: string,
		skills?: PromptSkill[],
	): Promise<string>;
	sendCommand(node: string, session: string, name: string, text: string): Promise<unknown>;
	listSessionQueue(node: string, session: string): Promise<QueuedPrompt[]>;
	enqueueSessionPrompt(
		node: string,
		session: string,
		input: QueuePromptInput,
	): Promise<QueuedPrompt>;
	cancelQueuedPrompt(node: string, session: string, queueID: string): Promise<unknown>;
	sendQueuedPromptNow(node: string, session: string, queueID: string): Promise<QueuedPrompt>;
	listCatalog(node: string, directory: string): Promise<Catalog>;
	listNodeCommands(
		node: string,
		input: { engine: Engine; scope: CommandScope; directory?: string },
	): Promise<{ commands: NodeCommand[] }>;
	saveNodeCommand(node: string, input: SaveNodeCommandInput): Promise<NodeCommand>;
	deleteNodeCommand(
		node: string,
		input: { engine: Engine; scope: CommandScope; directory?: string; name: string },
	): Promise<{ name: string; scope: CommandScope }>;
	listNodeModels(
		node: string,
		engine: "opencode" | "dsh" | "pi" | "codex",
		directory: string,
	): Promise<ModelCatalog>;
	selectSessionModel(node: string, session: string, model: ModelRef): Promise<ModelRef>;
	interruptSession(node: string, session: string): Promise<InterruptResult>;
	replyPermission(
		node: string,
		session: string,
		permissionID: string,
		decision: "once" | "always" | "reject",
		message?: string,
	): Promise<unknown>;
	listPermissions(node: string, session: string): Promise<PermissionRequest[]>;
	listPendingForms(node: string, session: string): Promise<PendingForm[]>;
	replyForm(
		node: string,
		session: string,
		formID: string,
		answer: Record<string, FormAnswerValue>,
	): Promise<unknown>;
	cancelForm(node: string, session: string, formID: string, message?: string): Promise<unknown>;
	listNodeForms(node: string, directory?: string): Promise<PendingForm[]>;
	replyNodeForm(
		node: string,
		formID: string,
		directory: string,
		answer: Record<string, FormAnswerValue>,
	): Promise<unknown>;
	cancelNodeForm(
		node: string,
		formID: string,
		directory: string,
		message?: string,
	): Promise<unknown>;
	sessionDiff(node: string, session: string, directory: string): Promise<FileDiff[]>;
	listFiles(node: string, directory: string, path: string): Promise<FileInfo[]>;
	readFile(
		node: string,
		directory: string,
		path: string,
		maxBytes?: number,
	): Promise<FileReadResult>;
	/** 文件整份下载地址；同源部署直接交给浏览器，鉴权沿用当前 Cookie。 */
	fileDownloadUrl(node: string, directory: string, path: string): string;
	uploadFile(node: string, directory: string, form: FormData): Promise<UploadedFile>;
	createPTY(
		node: string,
		session: string,
		directory: string,
		cols: number,
		rows: number,
	): Promise<PersistentTerminal>;
	closePTY(node: string, session: string, ptyID: string): Promise<unknown>;
	getOverview(): Promise<OverviewNode[]>;
	listProjects(): Promise<ProjectSummary[]>;
	createProject(node: string, name: string): Promise<ProjectCreateResult>;
	routeTask(node: string, directory: string, text: string): Promise<TaskRouteDecision>;
	setProjectPrimaryNode(projectKey: string, node: string): Promise<unknown>;
	setProjectArchived(projectKey: string, archived: boolean): Promise<unknown>;
	listSchedules(): Promise<Schedule[]>;
	createSchedule(input: ScheduleInput): Promise<Schedule>;
	updateSchedule(id: string, patch: SchedulePatch): Promise<Schedule>;
	deleteSchedule(id: string): Promise<unknown>;
	runSchedule(id: string): Promise<ScheduleRun>;
	listScheduleRuns(id: string, limit?: number): Promise<ScheduleRun[]>;
	getUsageSummary(query: UsageQuery): Promise<UsageSummary>;
	listUsageSessions(query: UsageSessionsQuery): Promise<UsageSessionList>;
	getUsageSession(
		node: string,
		session: string,
		options?: { include_copied?: boolean },
	): Promise<UsageSessionDetail>;
	listUsageTurns(
		node: string,
		session: string,
		cursor?: string,
		limit?: number,
	): Promise<UsageTurnsPage>;
	getUsageStatus(): Promise<UsageStatus>;
	verifyUsage(input: {
		node_id: string;
		session_id: string;
		pages?: number;
		repair?: boolean;
	}): Promise<UsageVerifyReport>;
	getPreferences(): Promise<Record<string, string>>;
	setPreference(key: string, value: string): Promise<unknown>;
	listPendingPermissions(node: string, session: string): Promise<PendingPermission[]>;
	registerDevice(device: DeviceRegistration): Promise<Device>;
	listDevices(): Promise<Device[]>;
	deleteDevice(id: string): Promise<unknown>;
}

function query(values: Record<string, string | number | undefined>): string {
	const params = new URLSearchParams();
	for (const [key, value] of Object.entries(values)) {
		if (value !== undefined && value !== "") params.set(key, String(value));
	}
	const encoded = params.toString();
	return encoded ? `?${encoded}` : "";
}

// usageParams 只编码真正给出的过滤条件；空字符串一律忽略。
// 分页参数与过滤共用同一个 query()，否则会拼出第二个 `?`，tz 会被吃掉。
function usageParams(input: Partial<UsageSessionsQuery>): string {
	const bool = (value: boolean | undefined) =>
		value === undefined ? undefined : value ? "true" : "false";
	return query({
		from: input.from,
		to: input.to,
		tz: input.tz,
		group_by: input.group_by,
		node: input.node,
		project: input.project,
		engine: input.engine,
		model: input.model,
		include_children: bool(input.include_children),
		include_copied: bool(input.include_copied),
		offset: input.offset,
		limit: input.limit,
		order: input.order,
	});
}

export function createApiClient(ctx: RequestContext = {}): ApiClient {
	const baseUrl = ctx.baseUrl ?? "";
	const resolveHeaders = (): Record<string, string> =>
		typeof ctx.headers === "function" ? ctx.headers() : (ctx.headers ?? {});

	async function request<T>(path: string, init?: RequestInit): Promise<T> {
		const headers: Record<string, string> = { ...resolveHeaders() };
		// 只有字符串 body 才声明 JSON；FormData 的 boundary 必须由运行时生成。
		if (typeof init?.body === "string") headers["Content-Type"] = "application/json";

		const response = await fetch(`${baseUrl}${path}`, { ...init, headers });
		if (!response.ok) {
			let code = "http_error";
			let message = `request failed with status ${response.status}`;
			try {
				const body = (await response.json()) as { code?: string; message?: string };
				if (body.code) code = body.code;
				if (body.message) message = body.message;
			} catch {
				// Keep the status-derived message when the body is not JSON.
			}
			const error = new ApiError(response.status, code, message);
			// 鉴权探测与登录接口的 401 是「未登录」，不是「会话中途过期」：gate 自己
			// 处理 me() 401，登录表单处理凭据错误。若也触发钩子，调用方会重挂并再次
			// 探测 me()，401 -> 重挂 -> 401 无限循环。
			const isAuthProbe = path === "/api/me" || path.startsWith("/api/auth/");
			if (response.status === 401 && !isAuthProbe) ctx.onUnauthorized?.(error);
			throw error;
		}
		if (response.status === 204) return null as T;
		const text = await response.text();
		return (text ? JSON.parse(text) : null) as T;
	}

	return {
		getAuthMethods: () => request<AuthMethods>("/api/auth/methods"),

		login: (email, password) =>
			request<AuthResponse>("/api/auth/login", {
				method: "POST",
				body: JSON.stringify({ email, password }),
			}),

		register: (email, password) =>
			request<AuthResponse>("/api/auth/register", {
				method: "POST",
				body: JSON.stringify({ email, password }),
			}),

		logout: () => request<unknown>("/api/auth/session", { method: "DELETE" }),

		changePassword: (currentPassword, newPassword) =>
			request<unknown>("/api/auth/password", {
				method: "POST",
				body: JSON.stringify({ current_password: currentPassword, new_password: newPassword }),
			}),

		me: () => request<{ kind: string; role: string; user: AuthUser | null }>("/api/me"),

		claimPreview: (code) => request<ClaimPreview>(`/api/claim/${encodeURIComponent(code)}`),

		claimConfirm: (code) =>
			request<NodeView>(`/api/claim/${encodeURIComponent(code)}`, { method: "POST" }),

		createClaim: (nodeName) =>
			request<ClaimCode>("/api/node-claims", {
				method: "POST",
				body: JSON.stringify({ node_name: nodeName ?? "" }),
			}),

		deleteNode: (node) =>
			request<unknown>(`/api/nodes/${encodeURIComponent(node)}`, { method: "DELETE" }),

		renameNode: (node, name) =>
			request<NodeView>(`/api/nodes/${encodeURIComponent(node)}`, {
				method: "PATCH",
				body: JSON.stringify({ name }),
			}),

		setNodeColor: (node, color) =>
			request<NodeView>(`/api/nodes/${encodeURIComponent(node)}`, {
				method: "PATCH",
				body: JSON.stringify({ color }),
			}),

		listNodes: () => request<NodeView[]>("/api/nodes"),

		getNode: (node) => request<NodeView>(`/api/nodes/${encodeURIComponent(node)}`),

		getNodeProjects: async (node) => {
			const body = await request<{ projects?: NodeProject[] }>(
				`/api/nodes/${encodeURIComponent(node)}/projects`,
			);
			return Array.isArray(body?.projects) ? body.projects : [];
		},

		getNodeHealth: async (node) => {
			// 节点返回 Go 结构体的导出字段名，这里统一转成前端的小写形状。
			const raw = await request<{ Running: boolean; Mode: string; BaseURL?: string }>(
				`/api/nodes/${encodeURIComponent(node)}/health`,
			);
			return { running: raw.Running, mode: raw.Mode, base_url: raw.BaseURL ?? "" };
		},

		getNodeEngines: (node) =>
			request<Record<string, NodeEngineStatus>>(`/api/nodes/${encodeURIComponent(node)}/engines`),

		startEngine: (node, engine) =>
			request<NodeEngineStatus>(
				`/api/nodes/${encodeURIComponent(node)}/engines/${encodeURIComponent(engine)}/start`,
				{ method: "POST" },
			),

		restartEngine: (node, engine) =>
			request<unknown>(
				`/api/nodes/${encodeURIComponent(node)}/engines/${encodeURIComponent(engine)}/restart`,
				{ method: "POST" },
			),

		stopEngine: (node, engine) =>
			request<unknown>(
				`/api/nodes/${encodeURIComponent(node)}/engines/${encodeURIComponent(engine)}/stop`,
				{ method: "POST" },
			),

		startOpenCode: (node) =>
			request<unknown>(`/api/nodes/${encodeURIComponent(node)}/opencode/start`, {
				method: "POST",
			}),

		restartOpenCode: (node) =>
			request<unknown>(`/api/nodes/${encodeURIComponent(node)}/opencode/restart`, {
				method: "POST",
			}),

		stopOpenCode: (node) =>
			request<unknown>(`/api/nodes/${encodeURIComponent(node)}/opencode/stop`, {
				method: "POST",
			}),

		getNodeModelConfig: (node) =>
			request<NodeModelConfig>(`/api/nodes/${encodeURIComponent(node)}/model-config`),

		setNodeDefaultModel: (node, model) =>
			request<NodeModelConfig>(`/api/nodes/${encodeURIComponent(node)}/model-config/default`, {
				method: "PUT",
				body: JSON.stringify({ model }),
			}),

		saveNodeProvider: (node, providerID, input) =>
			request<NodeModelConfig>(
				`/api/nodes/${encodeURIComponent(node)}/model-config/providers/${encodeURIComponent(providerID)}`,
				{
					method: "PUT",
					body: JSON.stringify({
						name: input.name,
						base_url: input.baseURL,
						model_id: input.modelID,
						model_name: input.modelName,
						key: input.key ?? "",
					}),
				},
			),

		deleteNodeProvider: (node, providerID) =>
			request<NodeModelConfig>(
				`/api/nodes/${encodeURIComponent(node)}/model-config/providers/${encodeURIComponent(providerID)}`,
				{ method: "DELETE" },
			),

		saveNodeCredential: (node, providerID, key) =>
			request<NodeModelConfig>(`/api/nodes/${encodeURIComponent(node)}/model-config/credentials`, {
				method: "POST",
				body: JSON.stringify({ provider_id: providerID, key }),
			}),

		deleteNodeCredential: (node, credentialID) =>
			request<NodeModelConfig>(
				`/api/nodes/${encodeURIComponent(node)}/model-config/credentials/${encodeURIComponent(credentialID)}`,
				{ method: "DELETE" },
			),

		listSessions: (node, directory) =>
			request<Session[]>(`/api/sessions${query({ node, directory })}`),

		listChildSessions: (node, session, directory) =>
			request<Session[]>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/children` +
					query({ directory }),
			),

		createSession: (node, directory, engine, model) =>
			request<Session>("/api/sessions", {
				method: "POST",
				body: JSON.stringify({
					node_id: node,
					directory,
					engine,
					model: model ? { provider_id: model.providerID, model_id: model.id } : undefined,
				}),
			}),

		renameSession: (node, session, title) =>
			request<unknown>(`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}`, {
				method: "PATCH",
				body: JSON.stringify({ title }),
			}),

		deleteSession: (node, session) =>
			request<unknown>(`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}`, {
				method: "DELETE",
			}),

		forkSession: (node, session, before) =>
			request<Session>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/fork`,
				{
					method: "POST",
					body: JSON.stringify({ before }),
				},
			),

		listMessages: async (node, session, cursor, limit) => {
			// 老控制面把 agent 的数组直接透传；统一成 MessagePage，调用方只认一种形状。
			const body = await request<MessagePage | Message[]>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/messages${query({ cursor, limit })}`,
			);
			return Array.isArray(body) ? { messages: body } : body;
		},

		sendPrompt: (node, session, text, idempotencyKey, skills) =>
			request<string>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/prompt`,
				{
					method: "POST",
					body: JSON.stringify({
						text,
						idempotency_key: idempotencyKey,
						...(skills?.length ? { skills } : {}),
					}),
				},
			),

		sendCommand: (node, session, name, text) =>
			request<unknown>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/command`,
				{ method: "POST", body: JSON.stringify({ name, text }) },
			),

		listSessionQueue: (node, session) =>
			request<QueuedPrompt[]>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/queue`,
			),

		enqueueSessionPrompt: (node, session, input) =>
			request<QueuedPrompt>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/queue`,
				{ method: "POST", body: JSON.stringify(input) },
			),

		cancelQueuedPrompt: (node, session, queueID) =>
			request<unknown>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/queue/${encodeURIComponent(queueID)}`,
				{ method: "DELETE" },
			),

		sendQueuedPromptNow: (node, session, queueID) =>
			request<QueuedPrompt>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/queue/${encodeURIComponent(queueID)}/send`,
				{ method: "POST" },
			),

		listCatalog: (node, directory) =>
			request<Catalog>(`/api/nodes/${encodeURIComponent(node)}/catalog${query({ directory })}`),

		listNodeCommands: (node, input) =>
			request<{ commands: NodeCommand[] }>(
				`/api/nodes/${encodeURIComponent(node)}/commands${query({
					engine: input.engine,
					scope: input.scope,
					directory: input.directory,
				})}`,
			),

		saveNodeCommand: (node, input) => {
			const { name, ...body } = input;
			return request<NodeCommand>(
				`/api/nodes/${encodeURIComponent(node)}/commands/${encodeURIComponent(name)}`,
				{ method: "PUT", body: JSON.stringify(body) },
			);
		},

		deleteNodeCommand: (node, input) =>
			request<{ name: string; scope: CommandScope }>(
				`/api/nodes/${encodeURIComponent(node)}/commands/${encodeURIComponent(input.name)}${query({
					engine: input.engine,
					scope: input.scope,
					directory: input.directory,
				})}`,
				{ method: "DELETE" },
			),

		listNodeModels: (node, engine, directory) =>
			request<ModelCatalog>(
				`/api/nodes/${encodeURIComponent(node)}/models${query({ engine, directory })}`,
			),

		selectSessionModel: (node, session, model) =>
			request<ModelRef>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/model`,
				{
					method: "POST",
					body: JSON.stringify({ provider_id: model.providerID, model_id: model.id }),
				},
			),

		interruptSession: (node, session) =>
			request<InterruptResult>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/interrupt`,
				{ method: "POST" },
			),

		replyPermission: (node, session, permissionID, decision, message) =>
			request<unknown>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/permissions/${encodeURIComponent(permissionID)}/reply`,
				{ method: "POST", body: JSON.stringify({ decision, message }) },
			),

		listPermissions: (node, session) =>
			request<PermissionRequest[]>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/permissions`,
			),

		sessionDiff: (node, session, directory) =>
			request<FileDiff[]>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/diff${query({ directory })}`,
			),

		listFiles: (node, directory, path) =>
			request<FileInfo[]>(
				`/api/nodes/${encodeURIComponent(node)}/files${query({ directory, path })}`,
			),

		readFile: (node, directory, path, maxBytes) =>
			request<FileReadResult>(
				`/api/nodes/${encodeURIComponent(node)}/files/content${query({ directory, path, max_bytes: maxBytes })}`,
			),

		fileDownloadUrl: (node, directory, path) =>
			`${baseUrl}/api/nodes/${encodeURIComponent(node)}/files/download${query({ directory, path })}`,

		uploadFile: (node, directory, form) =>
			request<UploadedFile>(
				`/api/nodes/${encodeURIComponent(node)}/files/upload${query({ directory })}`,
				{ method: "POST", body: form as unknown as BodyInit },
			),

		createPTY: (node, session, directory, cols, rows) =>
			request<PersistentTerminal>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/pty`,
				{
					method: "POST",
					body: JSON.stringify({ directory, cols, rows }),
				},
			),

		closePTY: (node, session, ptyID) =>
			request<unknown>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/pty/${encodeURIComponent(ptyID)}`,
				{ method: "DELETE" },
			),

		getOverview: async () => {
			const body = await request<{ nodes?: OverviewNode[] }>("/api/overview");
			return body.nodes ?? [];
		},

		listProjects: async () => {
			// 老控制面没有这个接口，会回 404；调用方需要能拿到空列表而不是崩溃，
			// 因此这里只负责解包，缺字段一律当空。
			const body = await request<{ projects?: ProjectSummary[] }>("/api/projects");
			return Array.isArray(body?.projects) ? body.projects : [];
		},

		createProject: (node, name) =>
			request<ProjectCreateResult>(`/api/nodes/${encodeURIComponent(node)}/projects`, {
				method: "POST",
				body: JSON.stringify({ name }),
			}),

		routeTask: (node, directory, text) =>
			request<TaskRouteDecision>("/api/tasks/route", {
				method: "POST",
				body: JSON.stringify({ node_id: node, directory, text }),
			}),

		setProjectPrimaryNode: (projectKey, node) =>
			request<unknown>(`/api/projects/${encodeURIComponent(projectKey)}/primary-node`, {
				method: "PUT",
				body: JSON.stringify({ node_id: node }),
			}),

		setProjectArchived: (projectKey, archived) =>
			request<unknown>(`/api/projects/${encodeURIComponent(projectKey)}/archived`, {
				method: "PUT",
				body: JSON.stringify({ archived }),
			}),

		listSchedules: () => request<Schedule[]>("/api/schedules"),

		createSchedule: (input) =>
			request<Schedule>("/api/schedules", { method: "POST", body: JSON.stringify(input) }),

		updateSchedule: (id, patch) =>
			request<Schedule>(`/api/schedules/${encodeURIComponent(id)}`, {
				method: "PATCH",
				body: JSON.stringify(patch),
			}),

		deleteSchedule: (id) =>
			request<unknown>(`/api/schedules/${encodeURIComponent(id)}`, { method: "DELETE" }),

		runSchedule: (id) =>
			request<ScheduleRun>(`/api/schedules/${encodeURIComponent(id)}/run`, { method: "POST" }),

		listScheduleRuns: (id, limit) =>
			request<ScheduleRun[]>(`/api/schedules/${encodeURIComponent(id)}/runs${query({ limit })}`),

		getUsageSummary: (query) => request<UsageSummary>(`/api/usage/summary${usageParams(query)}`),

		listUsageSessions: (query) =>
			request<UsageSessionList>(`/api/usage/sessions${usageParams(query)}`),

		getUsageSession: (node, session, options) =>
			request<UsageSessionDetail>(
				`/api/usage/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}` +
					usageParams({ from: "", to: "", include_copied: options?.include_copied }),
			),

		listUsageTurns: (node, session, cursor, limit) =>
			request<UsageTurnsPage>(
				`/api/usage/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/turns` +
					query({ limit, cursor }),
			),

		getUsageStatus: () => request<UsageStatus>("/api/usage/status"),

		verifyUsage: (input) =>
			request<UsageVerifyReport>("/api/usage/verify", {
				method: "POST",
				body: JSON.stringify(input),
			}),

		getPreferences: async () => {
			const body = await request<{ values?: Record<string, string> }>("/api/preferences");
			return body?.values ?? {};
		},

		setPreference: (key, value) =>
			request<unknown>(`/api/preferences/${encodeURIComponent(key)}`, {
				method: "PUT",
				body: JSON.stringify({ value }),
			}),

		listPendingPermissions: async (node, session) => {
			// 控制面把 agent 的快照原样透传，形状是数组；事件里的卡片用 session_id，
			// 这里做一次字段归一，调用方不必区分两种来源。
			const snapshot = await request<PermissionRequest[]>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/permissions`,
			);
			return snapshot.map((permission) => ({
				id: permission.id,
				session_id: permission.sessionID || session,
				action: permission.action,
				resources: permission.resources ?? [],
				message: permission.message ?? undefined,
			}));
		},

		listPendingForms: async (node, session) => {
			const forms = await request<WireForm[]>(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/forms`,
			);
			return forms.map((form) => normalizeForm(form, session));
		},

		replyForm: (node, session, formID, answer) =>
			request(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/forms/` +
					`${encodeURIComponent(formID)}/reply`,
				{ method: "POST", body: JSON.stringify({ answer }) },
			),

		cancelForm: (node, session, formID, message) =>
			request(
				`/api/sessions/${encodeURIComponent(node)}/${encodeURIComponent(session)}/forms/` +
					`${encodeURIComponent(formID)}` +
					query({ message }),
				{ method: "DELETE" },
			),

		listNodeForms: async (node, directory) => {
			const forms = await request<WireForm[]>(
				`/api/nodes/${encodeURIComponent(node)}/forms${query({ directory })}`,
			);
			return forms.map((form) => normalizeForm(form, form.sessionID ?? "global", directory));
		},

		replyNodeForm: (node, formID, directory, answer) =>
			request(`/api/nodes/${encodeURIComponent(node)}/forms/${encodeURIComponent(formID)}/reply`, {
				method: "POST",
				body: JSON.stringify({ directory, answer }),
			}),

		cancelNodeForm: (node, formID, directory, message) =>
			request(
				`/api/nodes/${encodeURIComponent(node)}/forms/${encodeURIComponent(formID)}` +
					query({ directory, message }),
				{ method: "DELETE" },
			),

		registerDevice: (device) =>
			request<Device>("/api/devices", {
				method: "POST",
				body: JSON.stringify(device),
			}),

		listDevices: () => request<Device[]>("/api/devices"),

		deleteDevice: (id) =>
			request<unknown>(`/api/devices/${encodeURIComponent(id)}`, { method: "DELETE" }),
	};
}

type WireForm = Omit<PendingForm, "session_id" | "fields"> & {
	sessionID?: string;
	fields?: FormField[];
};

function normalizeForm(form: WireForm, sessionID: string, directory?: string): PendingForm {
	return {
		id: form.id,
		session_id: form.sessionID || sessionID,
		title: form.title || "",
		metadata: form.metadata,
		fields: form.fields ?? [],
		directory: form.directory || directory,
	};
}
