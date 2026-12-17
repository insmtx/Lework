"use client";

import type { Catalog, PromptSkill, QueuedPrompt, UsageSessionDetail } from "@lework/api";
import { runningTurnStartedAt } from "@lework/api";
import { Badge } from "@lework/ui/components/ui/badge";
import { Button } from "@lework/ui/components/ui/button";
import { Input } from "@lework/ui/components/ui/input";
import { cn } from "@lework/ui/lib/utils";
import {
	Archive,
	ArchiveRestore,
	ChevronLeft,
	FileDiff,
	FolderTree,
	Loader2,
	MessageSquare,
	RefreshCw,
	Square,
	SquareTerminal,
	Workflow,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import {
	formatCosts,
	formatDuration,
	formatTokens,
	totalInputTokens,
} from "../console-app/control-plane/usage-format";
import { consoleSessionPath } from "../console-app/routes";
import { useControlApi } from "../context";
import {
	engineLabel,
	hasAlwaysApproval,
	hasModelSelection,
	hasTerminal,
	sessionEngine,
} from "../engines";
import { nodeColorStyle } from "../node-colors";
import { useSpeechFocus } from "../speech-focus";
import type {
	FormAnswerValue,
	Message,
	ModelOption,
	ModelRef,
	NodeView,
	PendingForm,
	PermissionRequest,
	Session,
} from "../types";
import { Conversation } from "./conversation";
import { DiffView } from "./diff-view";
import { FileBrowser } from "./file-browser";
import { LiveDuration } from "./live-duration";
import { ModelPicker } from "./model-picker";
import { SidebarToggleButton } from "./sidebar-toggle-button";
import { TerminalPanel } from "./terminal-panel";

type Tab = "conversation" | "diff" | "files" | "terminal";

interface SessionPanelProps {
	node: NodeView | null;
	session: Session | null;
	messages: Message[];
	permissions: PermissionRequest[];
	forms: PendingForm[];
	streamConnected: boolean;
	loadingMessages: boolean;
	interrupting: boolean;
	onSend: (text: string, files: File[], skills?: PromptSkill[]) => Promise<void>;
	onSendCommand?: (name: string, text: string, files: File[]) => Promise<void>;
	onQueueSend?: (
		text: string,
		files: File[],
		skills?: PromptSkill[],
		commandName?: string,
	) => Promise<void>;
	queuedPrompts?: QueuedPrompt[];
	queueError?: string | null;
	onCancelQueued?: (id: string) => Promise<void>;
	onSendQueuedNow?: (id: string) => Promise<void>;
	running?: boolean;
	catalog?: Catalog;
	catalogLoading?: boolean;
	onInterrupt: () => Promise<void>;
	onSubmitForm: (form: PendingForm, answer: Record<string, FormAnswerValue>) => Promise<void>;
	onCancelForm: (form: PendingForm) => Promise<void>;
	onResolvePermission: (
		permission: PermissionRequest,
		decision: "once" | "always" | "reject",
		message?: string,
	) => Promise<void>;
	onRefresh: () => void;
	hasOlder: boolean;
	loadingOlder: boolean;
	onLoadOlder: () => Promise<void>;
	/** 在某一轮对话结束后分叉；before 为空表示复制全部历史。 */
	onFork?: (before?: string) => void | Promise<void>;
	/** 离线时禁用发送、审批与中断。 */
	offline?: boolean;
	/** 当前会话是否已归档；与 onToggleArchived 成对出现。 */
	archived?: boolean;
	onToggleArchived?: () => void;
	/** 手机端单栏模式下的返回按钮；桌面端不传。 */
	onBack?: () => void;
	/** 派生用量；尚未采集（新会话）时为 null，面板静默隐藏这一行。 */
	usage?: UsageSessionDetail | null;
}

const tabs: Array<{ key: Tab; label: string; short: string; icon: typeof MessageSquare }> = [
	{ key: "conversation", label: "对话", short: "对话", icon: MessageSquare },
	{ key: "diff", label: "Diff", short: "Diff", icon: FileDiff },
	{ key: "files", label: "文件", short: "文件", icon: FolderTree },
	{ key: "terminal", label: "终端", short: "终端", icon: SquareTerminal },
];

export function SessionPanel({
	node,
	session,
	messages,
	permissions,
	forms,
	streamConnected,
	loadingMessages,
	interrupting,
	onSend,
	onSendCommand,
	onQueueSend,
	queuedPrompts,
	queueError,
	onCancelQueued,
	onSendQueuedNow,
	running,
	catalog,
	catalogLoading,
	onInterrupt,
	onSubmitForm,
	onCancelForm,
	onResolvePermission,
	onRefresh,
	hasOlder,
	loadingOlder,
	onLoadOlder,
	onFork,
	offline = false,
	archived = false,
	onToggleArchived,
	onBack,
	usage,
}: SessionPanelProps) {
	const [tab, setTab] = useState<Tab>("conversation");
	const [fileRequest, setFileRequest] = useState<{ path: string; key: number } | null>(null);
	const [localModel, setLocalModel] = useState<ModelRef | null>(null);
	const [modelError, setModelError] = useState<string | null>(null);
	const [editingTitle, setEditingTitle] = useState(false);
	const [titleDraft, setTitleDraft] = useState("");
	const [savingTitle, setSavingTitle] = useState(false);
	const [titleError, setTitleError] = useState<string | null>(null);
	const titleSavingRef = useRef(false);
	const titleCancelRef = useRef(false);
	// 面板跨会话复用：旧会话的请求晚失败时不能把错误写到新会话上。
	const liveSessionRef = useRef<string | null>(null);
	const speechFocus = useSpeechFocus();
	const { client } = useControlApi();

	useEffect(() => {
		setLocalModel(session?.model ?? null);
		setModelError(null);
	}, [session?.id, session?.model]);

	useEffect(() => {
		setTab("conversation");
		setFileRequest(null);
		setEditingTitle(false);
		setTitleError(null);
		titleCancelRef.current = false;
		titleSavingRef.current = false;
		liveSessionRef.current = session?.id ?? null;
	}, [session?.id]);

	// 点提示条跳回的可能就是当前会话：地址不变，只能靠这个信号切回对话页签。
	useEffect(() => {
		if (speechFocus === 0) return;
		setTab("conversation");
	}, [speechFocus]);

	if (!session) {
		return (
			<div className="flex h-full flex-col">
				<div className="flex h-14 items-center gap-2 border-b px-4">
					<SidebarToggleButton className="-ml-1 shrink-0" />
					<div className="flex items-center gap-2 text-sm text-muted-foreground">
						<Workflow className="size-4" /> 选择或新建一个会话
					</div>
				</div>
				<div className="m-auto max-w-md p-6 text-center">
					<div className="mx-auto mb-3 flex size-12 items-center justify-center rounded-2xl bg-muted">
						<MessageSquare className="size-5 text-muted-foreground" />
					</div>
					<h2 className="text-sm font-medium">未选择会话</h2>
					<p className="mt-1 text-xs text-muted-foreground">
						从左侧列表选择一个会话，或在在线节点上用绝对目录新建一个。
					</p>
				</div>
			</div>
		);
	}

	const directory = session.directory || "";
	const openFile = (path: string) => {
		setFileRequest((prev) => ({ path, key: (prev?.key ?? 0) + 1 }));
		setTab("files");
	};
	const directoryMissing = directory === "";
	const nodeStyle = nodeColorStyle(node?.color);
	const engine = sessionEngine(session);
	const liveStart = session.running ? runningTurnStartedAt(messages) : 0;
	const visibleTabs = hasTerminal(engine) ? tabs : tabs.filter((item) => item.key !== "terminal");
	// codex 没有 PTY：即便状态里残留 terminal，也只渲染对话页。
	const activeTab = visibleTabs.some((item) => item.key === tab) ? tab : "conversation";

	const chooseModel = async (option: ModelOption) => {
		if (!node) return;
		const ref: ModelRef = { providerID: option.providerID, id: option.id };
		const previous = localModel;
		setLocalModel(ref);
		setModelError(null);
		try {
			await client.selectSessionModel(node.id, session.id, ref);
		} catch (caught) {
			setLocalModel(previous);
			setModelError(caught instanceof Error ? caught.message : "切换模型失败");
		}
	};

	const startTitleEdit = () => {
		if (!session) return;
		titleCancelRef.current = false;
		setTitleDraft(session.title ?? "");
		setEditingTitle(true);
		setTitleError(null);
	};

	const cancelTitleEdit = () => {
		titleCancelRef.current = true;
		setEditingTitle(false);
	};

	const saveTitle = async () => {
		if (titleCancelRef.current) {
			titleCancelRef.current = false;
			return;
		}
		if (!session || !node || titleSavingRef.current) return;
		const next = titleDraft.trim();
		if (!next || next === (session.title ?? "")) {
			setEditingTitle(false);
			return;
		}
		titleSavingRef.current = true;
		setSavingTitle(true);
		setTitleError(null);
		const targetID = session.id;
		try {
			await client.renameSession(node.id, targetID, next);
			if (liveSessionRef.current !== targetID) return;
			setEditingTitle(false);
			onRefresh();
		} catch (caught) {
			if (liveSessionRef.current !== targetID) return;
			setTitleError(caught instanceof Error ? caught.message : "无法重命名会话");
		} finally {
			titleSavingRef.current = false;
			if (liveSessionRef.current === targetID) setSavingTitle(false);
		}
	};

	return (
		<div className="flex h-full min-h-0 flex-col">
			{nodeStyle ? (
				<div aria-hidden className={cn("h-0.5 w-full shrink-0", nodeStyle.line)} />
			) : null}
			<header className="shrink-0 border-b px-3 py-2.5 md:px-4 md:py-3">
				<div className="flex items-start gap-2 md:gap-3">
					<SidebarToggleButton className="-ml-1 mt-0.5 shrink-0" />
					{onBack ? (
						<Button
							variant="ghost"
							size="icon-sm"
							className="-ml-1 mt-0.5 shrink-0"
							onClick={onBack}
							aria-label="返回会话列表"
						>
							<ChevronLeft className="size-4" />
						</Button>
					) : null}
					<div className="min-w-0 flex-1">
						<div className="flex min-w-0 items-center gap-2">
							{editingTitle ? (
								<Input
									aria-label="会话标题"
									placeholder="会话标题"
									autoFocus
									value={titleDraft}
									disabled={savingTitle}
									onFocus={(event) => event.currentTarget.select()}
									onChange={(event) => setTitleDraft(event.target.value)}
									onKeyDown={(event) => {
										if (event.key === "Enter") void saveTitle();
										if (event.key === "Escape") cancelTitleEdit();
									}}
									onBlur={() => void saveTitle()}
									className="h-7 min-w-0 flex-1 text-sm font-semibold"
								/>
							) : (
								<h1 className="min-w-0 truncate text-sm font-semibold">
									<button
										type="button"
										onClick={startTitleEdit}
										title="重命名会话"
										className="max-w-full truncate text-left hover:underline"
									>
										{session.title || session.id}
									</button>
								</h1>
							)}
							<Badge
								variant={node?.connected ? "secondary" : "outline"}
								className="max-w-24 shrink-0 gap-1.5 truncate md:max-w-40"
							>
								{nodeStyle ? (
									<span
										aria-hidden
										className={cn("size-1.5 shrink-0 rounded-full", nodeStyle.dot)}
									/>
								) : null}
								<span className="truncate">{node?.name ?? "未知节点"}</span>
							</Badge>
							<Badge
								variant={engine === "codex" ? "outline" : "secondary"}
								className="shrink-0 text-[11px]"
							>
								{engineLabel(engine)}
							</Badge>
							{hasModelSelection(node) ? (
								<ModelPicker
									nodeID={node?.id ?? ""}
									engine={engine}
									directory={directory}
									value={localModel}
									disabled={!node?.connected || offline}
									onSelect={(option) => void chooseModel(option)}
								/>
							) : null}
						</div>
						{titleError ? (
							<p role="alert" className="mt-1 text-[11px] font-medium text-destructive">
								{titleError}
							</p>
						) : null}
						<div className="mt-1 flex min-w-0 items-center gap-2 text-[11px] text-muted-foreground">
							<code className="truncate font-mono">{directory || "目录不可用"}</code>
							<span className="shrink-0">·</span>
							<code className="hidden shrink-0 font-mono sm:inline">{session.id}</code>
						</div>
						{usage ? (
							<div className="mt-1.5 inline-flex flex-wrap items-center gap-x-2 gap-y-1 rounded-lg border border-[var(--lework-chat-border)] bg-[var(--lework-surface-soft)] px-2 py-1 text-[11px] text-[var(--lework-text-muted)]">
								<span className="tabular-nums font-medium text-[var(--lework-text)]">
									{usage.totals.turns} 轮
								</span>
								<span aria-hidden>·</span>
								<span className="tabular-nums">
									累计{" "}
									{liveStart > 0 ? (
										<LiveDuration baseMs={usage.totals.runtime_ms} startedAt={liveStart} />
									) : (
										formatDuration(usage.totals.runtime_ms)
									)}
								</span>
								{usage.session.tokens_known ? (
									<>
										<span aria-hidden>·</span>
										<span className="tabular-nums">
											{formatTokens(
												totalInputTokens(
													usage.totals.input_tokens,
													usage.totals.cache_read_tokens,
													usage.totals.cache_write_tokens,
												) + usage.totals.output_tokens,
											)}{" "}
											tokens
										</span>
									</>
								) : null}
								{usage.session.cost_known ? (
									<>
										<span aria-hidden>·</span>
										<span className="tabular-nums">{formatCosts(usage.totals.costs)}</span>
									</>
								) : null}
							</div>
						) : null}
						{!node?.connected ? (
							<p className="mt-1 text-[11px] font-medium text-destructive">
								节点离线，发送与审批会在它重新连接前失败。
							</p>
						) : null}
						{modelError ? (
							<p role="alert" className="mt-1 text-[11px] font-medium text-destructive">
								{modelError}
							</p>
						) : null}
					</div>
					<div className="flex shrink-0 items-center gap-1">
						<span
							className={cn(
								"mr-0.5 size-1.5 shrink-0 rounded-full md:mr-1",
								streamConnected ? "bg-[var(--lework-success)]" : "bg-[var(--lework-warning)]",
							)}
							title={streamConnected ? "实时连接已建立" : "实时连接重连中 — 仍可发送"}
						/>
						<Button
							variant="outline"
							size="icon-sm"
							className="md:hidden"
							onClick={() => void onInterrupt()}
							disabled={interrupting || !node?.connected || offline}
							aria-label="中断执行"
						>
							{interrupting ? (
								<Loader2 className="size-3.5 animate-spin" />
							) : (
								<Square className="size-3 fill-current" />
							)}
						</Button>
						<Button
							variant="outline"
							size="sm"
							className="hidden md:inline-flex"
							onClick={() => void onInterrupt()}
							disabled={interrupting || !node?.connected || offline}
						>
							{interrupting ? "停止中…" : "中断"}
						</Button>
						{onToggleArchived ? (
							<Button
								variant="ghost"
								size="icon-sm"
								aria-label={archived ? "取消归档" : "归档会话"}
								aria-pressed={archived}
								onClick={onToggleArchived}
							>
								{archived ? (
									<ArchiveRestore className="size-3.5" />
								) : (
									<Archive className="size-3.5" />
								)}
							</Button>
						) : null}
						<Button variant="ghost" size="icon-sm" onClick={onRefresh} aria-label="刷新会话">
							<RefreshCw className="size-3.5" />
						</Button>
					</div>
				</div>
				<nav className="-mx-1 mt-2 flex gap-1 overflow-x-auto px-1 pb-0.5 md:mt-3">
					{visibleTabs.map((item) => {
						const Icon = item.icon;
						return (
							<button
								type="button"
								key={item.key}
								onClick={() => setTab(item.key)}
								className={cn(
									"inline-flex shrink-0 items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium transition-colors md:px-2.5 md:py-1.5",
									activeTab === item.key
										? "bg-[var(--lework-primary-softer)] text-[var(--lework-primary)]"
										: "text-muted-foreground hover:bg-muted/60 hover:text-foreground",
								)}
							>
								<Icon className="size-3.5" />
								<span className="md:hidden">{item.short}</span>
								<span className="hidden md:inline">{item.label}</span>
							</button>
						);
					})}
				</nav>
			</header>

			{activeTab !== "conversation" && directoryMissing ? (
				<div className="m-4 rounded-lg border border-[var(--lework-warning-border)] bg-[var(--lework-warning-soft)] p-3 text-xs text-[var(--lework-warning)]">
					这个会话没有工作目录。Diff、文件和终端需要会话目录。
				</div>
			) : activeTab === "conversation" ? (
				<Conversation
					sessionID={session.id}
					nodeID={node?.id ?? ""}
					messages={messages}
					permissions={permissions}
					forms={forms}
					onSend={onSend}
					onSendCommand={onSendCommand}
					onQueueSend={onQueueSend}
					queuedPrompts={queuedPrompts}
					queueError={queueError}
					onCancelQueued={onCancelQueued}
					onSendQueuedNow={onSendQueuedNow}
					running={running}
					catalog={catalog}
					catalogLoading={catalogLoading}
					onInterrupt={onInterrupt}
					onSubmitForm={onSubmitForm}
					onCancelForm={onCancelForm}
					onResolvePermission={onResolvePermission}
					interrupting={interrupting}
					loading={loadingMessages}
					streamConnected={streamConnected}
					nodeConnected={(node?.connected ?? false) && !offline}
					allowAlways={hasAlwaysApproval(engine)}
					hasOlder={hasOlder}
					loadingOlder={loadingOlder}
					onLoadOlder={onLoadOlder}
					directory={directory}
					onOpenFile={openFile}
					onFork={onFork}
				/>
			) : activeTab === "diff" ? (
				<DiffView nodeID={node?.id ?? ""} sessionID={session.id} directory={directory} />
			) : activeTab === "files" ? (
				<FileBrowser
					nodeID={node?.id ?? ""}
					sourceHref={consoleSessionPath(node?.id ?? "", session.id)}
					directory={directory}
					initialPath={fileRequest?.path}
					requestKey={fileRequest?.key}
				/>
			) : (
				<TerminalPanel nodeID={node?.id ?? ""} sessionID={session.id} directory={directory} />
			)}
		</div>
	);
}
