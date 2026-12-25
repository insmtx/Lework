export interface NodeView {
	id: string;
	name: string;
	/** 每用户自己的节点颜色 token；空或缺省表示未设色。 */
	color?: string;
	os: string;
	arch: string;
	agent_version: string;
	capabilities: string[];
	/** 节点允许的工作目录；老 agent 不上报时为空数组或缺省。 */
	workspace_roots?: string[];
	/** 已归属某个账号；老控制面没有该字段时为 undefined。 */
	claimed?: boolean;
	connected: boolean;
	last_seen: string;
}

export interface NodeHealth {
	running: boolean;
	mode: string;
	base_url?: string;
}

/** 节点 OpenCode 是否可配置：未运行、外部实例或用户自设配置时都不能写。 */
export interface NodeModelService {
	running: boolean;
	mode: string;
	overlayActive: boolean;
	managedConfig: boolean;
	attachOnly: boolean;
}

export interface NodeModelRef {
	providerID: string;
	modelID: string;
}

export interface NodeModelProvider {
	id: string;
	name: string;
	activation: string;
	/** 由 lework overlay 声明，可以编辑或删除。 */
	managed: boolean;
	/** 已有 active 凭据。 */
	hasKey: boolean;
	/** 仅自定义 Provider 有：用于编辑表单预填。 */
	baseURL?: string;
	modelID?: string;
	modelName?: string;
}

export interface NodeModelOption {
	id: string;
	providerID: string;
	name: string;
}

export interface NodeModelCredential {
	id: string;
	integrationID: string;
	label: string;
	active: boolean;
}

export interface NodeModelIntegration {
	id: string;
	name: string;
}

/** 节点模型配置快照；永不含 API key。 */
export interface NodeModelConfig {
	service: NodeModelService;
	default: NodeModelRef | null;
	providers: NodeModelProvider[];
	models: NodeModelOption[];
	credentials: NodeModelCredential[];
	integrations: NodeModelIntegration[];
}

export interface NodeProviderInput {
	name: string;
	baseURL: string;
	modelID: string;
	modelName: string;
	/** 编辑已有 Provider 时留空表示不改动现有密钥。 */
	key?: string;
}

/** ModelRef 指向一个具体模型；providerID 为空表示引擎没有 provider 概念。 */
export interface ModelRef {
	providerID?: string;
	id: string;
}

/** ModelOption 是模型选择器的一项。 */
export interface ModelOption {
	providerID?: string;
	id: string;
	name: string;
}

/** ModelCatalog 是某引擎在某目录下实时可选的模型。 */
export interface ModelCatalog {
	models: ModelOption[];
	default?: ModelRef | null;
}

export interface Session {
	id: string;
	directory?: string;
	title?: string;
	updatedAt?: string;
	/** OpenCode 的项目 id；老控制面可能不返回。 */
	projectID?: string;
	/** 控制面解析出的项目卡 key；老控制面不返回，客户端退回 projectID/目录匹配。 */
	project_key?: string;
	/** 会话在项目根之下的相对路径；在项目根创建时为空。 */
	subpath?: string;
	/** 节点当前是否仍有未结束的执行（OpenCode time.busy > time.idle）。 */
	running?: boolean;
	/** 会话使用的引擎；缺省视为 opencode，兼容老控制面。 */
	engine?: "opencode" | "dsh" | "pi" | "codex";
	/** 会话下一次生成使用的模型；老节点不返回。 */
	model?: ModelRef | null;
	/** 非空表示这个会话由另一个会话分叉而来；老节点不返回。 */
	fork?: SessionFork | null;
}

/** SessionFork 记录分叉来源与分叉点（before/through 边界消息）。 */
export interface SessionFork {
	sessionID: string;
	boundary: {
		type: string;
		messageID?: string;
	};
}

/** NodeEngineStatus 是节点上单个引擎的运行状态（agent 已是 snake_case）。 */
export interface NodeEngineStatus {
	running: boolean;
	mode: string;
	base_url?: string;
	error?: string;
}

/** ProjectNode 描述项目在某个节点上的出现情况。 */
export interface ProjectNode {
	node_id: string;
	online: boolean;
	last_seen: string;
	/**
	 * 该项目在这台节点上的检出路径。同一 git 项目在不同机器上路径可能不同，
	 * 新建会话必须用它；老控制面缺省时退回项目顶层 canonical。
	 */
	canonical?: string;
}

/**
 * ProjectActivity 是项目最近动态的展示提示；控制面取不到时不返回。
 *
 * session_count 是在线节点上的顶层会话总数，recent_title 取最近一条有标题的
 * 会话，避免空标题的新会话把已有标题顶掉。
 */
export interface ProjectActivity {
	session_count: number;
	recent_title?: string;
	recent_at?: string;
}

/**
 * ProjectSummary 是控制面聚合后的项目视图。
 *
 * key 是聚合键（通常等于 id，无提交仓库为 "global:<canonical>"）；
 * primary_node_id / alias 来自用户偏好，未设置时缺省。
 */
export interface ProjectSummary {
	key: string;
	id: string;
	canonical: string;
	vcs?: string;
	primary_node_id?: string;
	alias?: string;
	/** 用户逻辑归档：项目沉底、不参与日常任务与定时计划，数据仍可访问。 */
	archived?: boolean;
	nodes: ProjectNode[];
	last_seen: string;
	activity?: ProjectActivity;
}

/** ProjectCreateResult 是 agent 在 workspace root 下建好空目录后的返回值。 */
export interface ProjectCreateResult {
	canonical: string;
}

/** TaskRouteDecision 是节点判断「任务放在哪里」的结论。 */
export type TaskRouteDecision =
	| { target: "inbox" }
	| { target: "project"; directory: string; name: string }
	| { target: "new"; name: string };

export interface MessageError {
	type: string;
	message: string;
	status?: number;
}

export type TimingKind =
	| "execution"
	| "turn"
	| "step"
	| "tool"
	| "reasoning"
	| "text"
	| "approval"
	| "question";

export type TimingSource = "engine" | "derived";

/** EventTiming 是引擎、控制面与前端共用的统一耗时区间契约。 */
export interface EventTiming {
	kind: TimingKind;
	id?: string;
	parent_id?: string;
	category?: string;
	started_at?: number;
	completed_at?: number;
	duration_ms?: number;
	status?: "running" | "completed" | "failed" | "interrupted" | "unknown";
	source?: TimingSource;
}

export interface ContentPart {
	type: string;
	text?: string;
	tool?: string;
	callID?: string;
	state?: unknown;
	timing?: EventTiming;
}

export interface Message {
	id: string;
	role: string;
	text?: string;
	parts?: ContentPart[];
	finish?: string;
	outcome?: string;
	error?: MessageError;
	/** 引擎上报的消息时间线（毫秒）；正在生成的轮次没有 completed。 */
	time?: MessageTime;
}

/** MessageTime 是单条消息的时间线；完成时间缺失表示仍在流式输出或被中断。 */
export interface MessageTime {
	created?: number;
	streamed?: number;
	completed?: number;
}

export interface InterruptResult {
	interrupted: boolean;
}

/** MessagePage 是一页按时间正序排列的消息；next 指向更早的一页。 */
export interface MessagePage {
	messages: Message[];
	previous?: string | null;
	next?: string | null;
}

export interface FileDiff {
	file: string;
	patch: string;
	additions: number;
	deletions: number;
	status: "added" | "deleted" | "modified";
}

export interface FileInfo {
	path: string;
	type: "file" | "directory";
}

export interface FileReadResult {
	path: string;
	encoding: "utf-8" | "base64";
	content: string;
	size: number;
	truncated: boolean;
}

/** 文件预览上限，与后端 maxFilePreviewBytes 保持一致；超出只提供下载。 */
export const MAX_FILE_PREVIEW_BYTES = 50 * 1024 * 1024;

/** UploadedFile 是节点写入后返回的最终相对路径（同名冲突时可能被改写）。 */
export interface UploadedFile {
	path: string;
	size: number;
}

export interface TerminalSize {
	cols: number;
	rows: number;
}

export interface PersistentTerminal {
	id: string;
	title: string;
	command: string;
	cwd: string;
	status: string;
	pid?: number;
	size?: TerminalSize;
}

export interface PermissionRequest {
	id: string;
	sessionID: string;
	action: string;
	resources: string[];
	message?: string | null;
}

export interface ControlEvent {
	node_id: string;
	session_id?: string;
	seq: number;
	type: string;
	data?: unknown;
	time: string;
	timing?: EventTiming;
}

export type SessionState = "running" | "waiting_permission" | "idle" | "error" | "offline";

export interface OverviewSession {
	session_id: string;
	title?: string;
	state: SessionState;
	pending_permissions: number;
	/** 该会话待回答的表单数；旧控制面缺省时按 0 处理。 */
	pending_forms?: number;
	last_activity: string;
	/** 子会话（subagent）的父会话 ID；顶层会话缺省。 */
	parent_id?: string;
}

export interface OverviewNode {
	node_id: string;
	name: string;
	connected: boolean;
	/** 位置级（global）表单数量；旧控制面缺省时按 0 处理。 */
	pending_forms?: number;
	sessions: OverviewSession[];
}

export interface PendingPermission {
	id: string;
	session_id: string;
	action: string;
	resources: string[];
	message?: string;
}

export type FormAnswerValue = string | boolean | number | string[];

export interface FormOption {
	value: string;
	label: string;
	description?: string;
}

export interface FormWhen {
	key: string;
	op: "eq" | "neq";
	value: string | boolean | number;
}

export interface FormField {
	key: string;
	type: "string" | "number" | "integer" | "boolean" | "multiselect" | "external";
	title?: string;
	description?: string;
	required?: boolean;
	hidden?: boolean;
	when?: FormWhen[];
	format?: string;
	placeholder?: string;
	minLength?: number;
	maxLength?: number;
	minItems?: number;
	maxItems?: number;
	minimum?: number;
	maximum?: number;
	default?: FormAnswerValue;
	options?: FormOption[];
	custom?: boolean;
	url?: string;
}

/** PendingForm 同时用于会话表单与 global 表单；global 时 directory 必有值。 */
export interface PendingForm {
	id: string;
	session_id: string;
	title: string;
	metadata?: { kind?: string };
	fields: FormField[];
	directory?: string;
}

export interface DeviceRegistration {
	name: string;
	platform: "android" | "ios";
	push_token: string;
}

export interface Device {
	id: string;
	name: string;
	platform: "android" | "ios";
	push_token: string;
	last_seen: string;
	created_at: string;
}

/** AuthMethods 是登录页在鉴权之前能拿到的全部信息。 */
export interface AuthMethods {
	initialized: boolean;
	registration_mode: "open" | "closed";
}

export interface AuthUser {
	id: string;
	email: string;
	role?: string;
	status?: string;
}

export interface AuthResponse {
	user: AuthUser;
	token: string;
}

/** ClaimPreview 是 5 位码对应的机器信息；确认前给用户看的就是它。 */
export interface ClaimPreview {
	code: string;
	node_name: string;
	os: string;
	arch: string;
	agent_version: string;
	expires_at: string;
}

/** ClaimCode 是网页为 `lework agent --code` 签出的短期认领码。 */
export interface ClaimCode {
	code: string;
	node_name: string;
	expires_at: string;
}

export type ScheduleCadence = "daily" | "weekly" | "interval";
export type ScheduleNotifyMode = "always" | "keyword";
export type ScheduleRunStatus = "pending" | "sent" | "failed" | "skipped";
export type ScheduleRunTrigger = "scheduled" | "manual";

/** ScheduleRun 是一次手动或定时触发的执行记录。 */
export interface ScheduleRun {
	id?: number;
	trigger?: ScheduleRunTrigger;
	status: ScheduleRunStatus;
	at: string;
	node_id?: string;
	session_id?: string;
	error?: string;
}

/** Schedule 是控制面保存的定时计划；next_run_at 为空表示不再触发。 */
export interface Schedule {
	id: string;
	project_key: string;
	name: string;
	instruction: string;
	timezone: string;
	cadence: ScheduleCadence;
	days_of_week: number[];
	hour: number;
	minute: number;
	interval_minutes: number;
	enabled: boolean;
	notify_mode: ScheduleNotifyMode;
	notify_keyword: string;
	next_run_at: string | null;
	last_run: ScheduleRun | null;
}

/** ScheduleInput 是新建计划的完整负载；enabled 缺省由控制面决定。 */
export interface ScheduleInput {
	project_key: string;
	name: string;
	instruction: string;
	timezone: string;
	cadence: ScheduleCadence;
	days_of_week: number[];
	hour: number;
	minute: number;
	interval_minutes: number;
	enabled?: boolean;
	notify_mode: ScheduleNotifyMode;
	notify_keyword: string;
}

export type SchedulePatch = Partial<Omit<ScheduleInput, "project_key">>;

/** NodeProject 是单个节点上报的 OpenCode workspace 记录。 */
export interface NodeProject {
	id: string;
	canonical: string;
	vcs?: string;
}

/** SkillInfo 是选择器展示的技能元数据；技能正文不离开 agent。 */
export interface SkillInfo {
	id: string;
	name: string;
	description: string;
}

/** CommandInfo 是可执行的斜杠命令元数据。 */
export interface CommandInfo {
	name: string;
	description: string;
}

/** Catalog 是当前节点、当前目录下可用的技能与命令。 */
export interface Catalog {
	skills: SkillInfo[];
	commands: CommandInfo[];
}

/** Engine 是节点上可切换的 Agent 引擎标识。 */
export type Engine = "opencode" | "dsh" | "pi" | "codex";

export type CommandScope = "global" | "project";

export type NodeCommandSource = "custom" | "builtin";

/** NodeCommand 是节点上一条可管理的斜杠命令；内置命令不可删除。 */
export interface NodeCommand {
	name: string;
	description: string;
	scope: CommandScope;
	source: NodeCommandSource;
	editable: boolean;
	/** 自定义命令的文件正文；内置命令没有文件，故为空。 */
	prompt?: string;
}

export interface SaveNodeCommandInput {
	engine: Engine;
	scope: CommandScope;
	directory?: string;
	name: string;
	description: string;
	prompt: string;
	/** overwrite 为 true 时覆盖已有自定义命令文件，否则同名保存报错。 */
	overwrite?: boolean;
}

/** PromptSkill 是随 prompt 一起提交的技能引用；OpenCode V2 靠它加载技能正文。 */
export interface PromptSkill {
	id: string;
}

/** QueuedPromptStatus 是服务端会话队列里的消息状态。 */
export type QueuedPromptStatus = "pending" | "sending" | "sent" | "paused" | "failed" | "canceled";

/** QueuedPrompt 是执行中排队、等待上一轮成功结束后自动发送的消息。 */
export interface QueuedPrompt {
	id: string;
	text: string;
	command_name?: string;
	skills?: PromptSkill[];
	status: QueuedPromptStatus;
	error?: string;
	created_at: string;
	sent_at?: string;
}

/** QueuePromptInput 是入队请求；附件已先上传并拼进 text。 */
export interface QueuePromptInput {
	text: string;
	command_name?: string;
	directory?: string;
	skills?: PromptSkill[];
}

/** UsageCost 是单一币种的金额，单位是 1e-6；多币种并列不换汇。 */
export interface UsageCost {
	currency: string;
	micros: number;
}

/** UsageTotals 是一段范围内的轮次聚合读数。 */
export interface UsageTotals {
	turns: number;
	runtime_ms: number;
	sessions: number;
	input_tokens: number;
	output_tokens: number;
	reasoning_tokens: number;
	cache_read_tokens: number;
	cache_write_tokens: number;
	costs: UsageCost[];
	/** 仅单一币种时出现，方便一行展示。 */
	cost_micros?: number;
	cost_currency?: string;
}

/** UsageBucket 是某个分组键（日期/项目/节点/模型/引擎）的聚合。 */
export interface UsageBucket {
	key: string;
	turns: number;
	runtime_ms: number;
	sessions: number;
	costs: UsageCost[];
	cost_micros?: number;
	cost_currency?: string;
}

/** UsageKnown 告诉前端指标是真的有值还是未知，未知显示破折号。 */
export interface UsageKnown {
	tokens: boolean;
	cost: boolean;
}

/** UsageSummary 是 `/api/usage/summary` 的响应。 */
export interface UsageSummary {
	range: { from: string; to: string; tz: string };
	totals: UsageTotals;
	buckets: UsageBucket[];
	known: UsageKnown;
}

/** UsageSessionRow 是会话维度的一行读数。 */
export interface UsageSessionRow {
	node_id: string;
	session_id: string;
	parent_id?: string;
	project_key: string;
	title: string;
	engine: string;
	model_provider?: string;
	model_id?: string;
	first_turn_at?: string;
	last_turn_at?: string;
	turn_count: number;
	runtime_ms: number;
	input_tokens: number;
	output_tokens: number;
	reasoning_tokens: number;
	cache_read_tokens: number;
	cache_write_tokens: number;
	costs: UsageCost[];
	tokens_known: boolean;
	cost_known: boolean;
	last_seen_at: string;
}

/** UsageSessionList 是 `/api/usage/sessions` 的响应。 */
export interface UsageSessionList {
	sessions: UsageSessionRow[];
	total: number;
}

/** UsageTurn 是单个轮次的明细。 */
export interface UsageTurn {
	turn_id: string;
	message_id: string;
	prompt_message_id?: string;
	prompt_at?: string;
	started_at: string;
	completed_at: string;
	duration_ms: number;
	copied: boolean;
	model_provider?: string;
	model_id?: string;
	engine: string;
	finish?: string;
	outcome?: string;
	input_tokens?: number;
	output_tokens?: number;
	reasoning_tokens?: number;
	cache_read_tokens?: number;
	cache_write_tokens?: number;
	cost_micros?: number;
	cost_currency?: string;
}

/** UsageTurnsPage 是会话明细的游标分页。 */
export interface UsageTurnsPage {
	turns: UsageTurn[];
	next?: string;
}

/** UsageSum 是引擎自报或本地求和的 token/cost 汇总。 */
export interface UsageSum {
	input_tokens: number;
	output_tokens: number;
	reasoning_tokens: number;
	cache_read_tokens: number;
	cache_write_tokens: number;
	cost_micros: number;
	cost_currency?: string;
}

/** UsageSessionDetail 是会话详情与两层对账读数。 */
export interface UsageSessionDetail {
	session: UsageSessionRow;
	totals: UsageTotals;
	reported?: UsageSum;
	computed: UsageSum;
	diff?: Partial<UsageSum>;
	synced_at: string;
	last_seen_at: string;
}

/** UsageStatusNode 是单个节点的采集状态。 */
export interface UsageStatusNode {
	node_id: string;
	name: string;
	online: boolean;
	last_started_at: string;
	last_finished_at?: string;
	last_error?: string;
	sessions_seen: number;
	sessions_failed: number;
	list_truncated: boolean;
}

/** UsageStatus 是采集健康度与数据范围。 */
export interface UsageStatus {
	nodes: UsageStatusNode[];
	leader: { owner?: string; until?: string; idle: boolean };
	data_range: { earliest?: string; latest?: string };
}

/** UsageMismatch 是一个轮次字段与源端不一致。 */
export interface UsageMismatch {
	turn_id: string;
	field: string;
	stored: unknown;
	source: unknown;
}

/** UsageVerifyReport 是按需核对结果；extra 只报告不删除。 */
export interface UsageVerifyReport {
	source_turns: number;
	stored_turns: number;
	truncated: boolean;
	missing: string[];
	extra: string[];
	mismatched: UsageMismatch[];
	reported?: UsageSum;
	computed?: UsageSum;
	diff?: Partial<UsageSum>;
	repaired: boolean;
}

/** UsageSessionsQuery 在公共过滤之外加上排序与分页。 */
export interface UsageSessionsQuery extends UsageQuery {
	offset?: number;
	limit?: number;
	/** activity（默认）| runtime | cost */
	order?: string;
}

/** UsageQuery 是用量查询的公共过滤参数。 */
export interface UsageQuery {
	from: string;
	to: string;
	tz?: string;
	group_by?: string;
	node?: string;
	project?: string;
	engine?: string;
	model?: string;
	include_children?: boolean;
	include_copied?: boolean;
}
