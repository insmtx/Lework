"use client";

import {
	type Catalog,
	forkBeforeAt,
	formatMessageTime,
	isTurnFinal,
	type PromptSkill,
	parseBackgroundResult,
	type QueuedPrompt,
	reasoningText,
} from "@lework/api";
import { MarkdownRenderer } from "@lework/app-ui/components/common/MarkdownRenderer";
import { desktopLocalPreview } from "@lework/app-ui/utils/open-external-link";
import { groupProcessRows } from "@lework/tool-view";
import { Button } from "@lework/ui/components/ui/button";
import { cn } from "@lework/ui/lib/utils";
import {
	Check,
	ChevronUp,
	Copy,
	GitFork,
	Loader2,
	MessageSquare,
	Square,
	Volume2,
} from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { consoleSessionPath } from "../console-app/routes";
import { useDisplayPreferences } from "../display-preferences";
import type { FormAnswerValue, Message, PendingForm, PermissionRequest } from "../types";
import { useSpeech } from "../use-speech";
import { Composer } from "./composer";
import { FormCard } from "./form-card";
import { PermissionCard } from "./permission-card";
import { ReasoningCard } from "./reasoning-card";
import { SyntheticResultCard } from "./synthetic-result-card";
import { ToolCardList } from "./tool-call/tool-card";

interface ConversationProps {
	sessionID: string;
	/** 消息跳回本会话时需要的节点标识。 */
	nodeID: string;
	messages: Message[];
	permissions: PermissionRequest[];
	forms: PendingForm[];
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
	/** 会话是否正在执行；决定是否显示「立即发送 / 排队发送」双按钮。 */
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
	interrupting: boolean;
	loading: boolean;
	/** SSE 事件流是否在线；只影响提示文案，不影响能否发送。 */
	streamConnected: boolean;
	/** 节点是否在线决定请求能否成功，是真正的发送开关。 */
	nodeConnected: boolean;
	/** dsh/pi 不提供 always 选项。 */
	allowAlways?: boolean;
	hasOlder: boolean;
	loadingOlder: boolean;
	onLoadOlder: () => Promise<void>;
	/** 会话目录；有目录且传入 onOpenFile 时，回复里的路径可点开。 */
	directory?: string;
	onOpenFile?: (path: string) => void;
	/** 在某一轮对话结束后分叉；before 为空表示复制全部历史。 */
	onFork?: (before?: string) => void | Promise<void>;
}

// 内容列随窗口变宽：全屏/大屏上不再缩成居中的一小块，同时保留行宽上限。
const CONTENT_COLUMN = "mx-auto w-full max-w-3xl lg:max-w-4xl xl:max-w-5xl 2xl:max-w-6xl";
const NEAR_TOP_THRESHOLD = 80;

function queueStatusLabel(status: QueuedPrompt["status"]): string {
	switch (status) {
		case "pending":
			return "等待上一轮结束";
		case "sending":
			return "发送中";
		case "paused":
			return "已暂停";
		case "failed":
			return "发送失败";
		default:
			return status;
	}
}

function roleLabel(role: string): string {
	if (role === "user") return "你";
	if (role === "assistant") return "助手";
	if (role === "idle") return "执行";
	if (role === "synthetic") return "事件";
	return role;
}

/** isTurnVisible 判断一条消息在展示偏好下是否还有可渲染的内容。 */
function isTurnVisible(
	message: Message,
	toolDisplay: "hidden" | "collapsed" | "expanded",
	processDisplay: "hidden" | "brief" | "full",
): boolean {
	if (message.role === "user" || message.role === "idle") return true;
	// synthetic 是后台任务等合成事件，随过程展示一起隐藏。
	if (message.role === "synthetic" && processDisplay === "hidden") return false;
	if ((message.text ?? "").trim() !== "") return true;
	if (message.error) return true;
	if (
		(message.parts ?? []).some(
			(part) => part.type === "tool" && (toolDisplay !== "hidden" || part.tool === "question"),
		)
	) {
		return true;
	}
	return processDisplay !== "hidden" && reasoningText(message) !== "";
}

function MessageTimestamp({ createdAt }: { createdAt?: number }) {
	const label = formatMessageTime(createdAt);
	if (!createdAt || !label) return null;
	return (
		<time
			dateTime={new Date(createdAt).toISOString()}
			className="shrink-0 text-[11px] tabular-nums text-muted-foreground"
		>
			{label}
		</time>
	);
}

function MessageTurn({
	message,
	nodeID,
	sessionID,
	directory,
	onOpenFile,
	processDisplay,
	toolDisplay,
	onFork,
}: {
	message: Message;
	nodeID: string;
	sessionID: string;
	directory?: string;
	onOpenFile?: (path: string) => void;
	processDisplay: "hidden" | "brief" | "full";
	toolDisplay: "hidden" | "collapsed" | "expanded";
	onFork?: () => void | Promise<void>;
}) {
	const backgroundResult =
		message.role === "synthetic" ? parseBackgroundResult(message.text ?? "") : null;
	const canSpeak = message.role === "assistant" && Boolean(message.text);
	const speech = useSpeech({
		key: message.id,
		text: message.text ?? "",
		done: Boolean(message.finish),
		source: canSpeak
			? { href: consoleSessionPath(nodeID, sessionID), label: "会话回复" }
			: undefined,
	});
	const [copied, setCopied] = useState(false);
	const [forking, setForking] = useState(false);
	const fork = async () => {
		if (!onFork || forking) return;
		setForking(true);
		try {
			await onFork();
		} finally {
			setForking(false);
		}
	};
	const copyMarkdown = async () => {
		await navigator.clipboard.writeText(message.text ?? "");
		setCopied(true);
		window.setTimeout(() => setCopied(false), 1500);
	};

	if (message.role === "user") {
		return (
			<div className="ml-auto flex max-w-[85%] flex-col items-end gap-1.5">
				<div className="flex items-center gap-2">
					<span className="text-[11px] font-medium tracking-wider text-[var(--lework-text-muted)]">
						你
					</span>
					<MessageTimestamp createdAt={message.time?.created} />
				</div>
				<div className="rounded-2xl rounded-br-sm bg-[var(--lework-primary-softer)] px-4 py-3 text-[15px] text-[var(--lework-text-strong)] shadow-sm md:text-sm">
					<div className="whitespace-pre-wrap break-words leading-relaxed [overflow-wrap:anywhere]">
						{message.text}
					</div>
				</div>
				{message.text ? (
					<div className="flex items-center gap-1">
						<Button
							variant="ghost"
							size="icon-xs"
							aria-label={copied ? "已复制完整内容" : "复制内容"}
							onClick={copyMarkdown}
						>
							{copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
						</Button>
					</div>
				) : null}
			</div>
		);
	}

	if (message.role === "idle") {
		const failed = message.outcome === "error" || Boolean(message.error);
		return (
			<div
				className={cn(
					"flex items-center gap-2 px-2 text-[11px]",
					failed ? "text-destructive" : "text-muted-foreground",
				)}
			>
				<span
					className={cn(
						"size-1.5 rounded-full",
						failed ? "bg-destructive" : "bg-[var(--lework-success)]",
					)}
				/>
				{failed ? message.error?.message || "执行失败" : "执行完成"}
				{message.outcome && !failed ? <span className="font-mono">{message.outcome}</span> : null}
			</div>
		);
	}

	// 过程隐藏时仍保留需要回答的 question 工具。
	const parts = message.parts?.filter(
		(part) => part.type === "tool" && (toolDisplay !== "hidden" || part.tool === "question"),
	);
	if (!isTurnVisible(message, toolDisplay, processDisplay)) return null;

	return (
		<div className="max-w-[92%] space-y-2">
			<div className="flex items-center gap-2">
				<span className="text-[11px] font-medium tracking-wider text-muted-foreground">
					{roleLabel(message.role)}
				</span>
				<MessageTimestamp createdAt={message.time?.created} />
				{message.finish ? (
					<span className="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">
						{message.finish}
					</span>
				) : null}
			</div>
			{backgroundResult ? (
				<div className="space-y-2">
					{backgroundResult.prefix ? (
						<MarkdownRenderer
							content={backgroundResult.prefix}
							className="markdown-body text-sm text-muted-foreground"
						/>
					) : null}
					<SyntheticResultCard
						result={backgroundResult}
						directory={directory}
						onOpenFile={onOpenFile}
					/>
				</div>
			) : message.text ? (
				<div className="rounded-2xl rounded-tl-sm border bg-card px-4 py-3 text-[15px] leading-relaxed shadow-sm md:text-sm">
					<MarkdownRenderer
						content={message.text}
						className="markdown-body"
						fileLinks={directory && onOpenFile ? { directory, onOpen: onOpenFile } : undefined}
						localPreview={desktopLocalPreview(nodeID)}
					/>
				</div>
			) : null}
			{processDisplay !== "hidden" ? (
				<ReasoningCard message={message} mode={processDisplay === "full" ? "full" : "brief"} />
			) : null}
			{parts?.length ? (
				<ToolCardList parts={parts} defaultExpanded={toolDisplay === "expanded"} />
			) : null}
			{message.error ? (
				<div className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive">
					{message.error.message}
				</div>
			) : null}
			{canSpeak || onFork ? (
				<div className="flex items-center gap-1">
					{canSpeak ? (
						<>
							<Button
								variant="ghost"
								size="icon-xs"
								aria-label={copied ? "已复制完整内容" : "复制完整内容 Markdown"}
								onClick={copyMarkdown}
							>
								{copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
							</Button>
							<Button
								variant="ghost"
								size="icon-xs"
								aria-label={speech.speaking ? "停止朗读" : "朗读此回复"}
								onClick={speech.toggle}
							>
								{speech.speaking ? (
									<Square className="size-3.5" />
								) : (
									<Volume2 className="size-3.5" />
								)}
							</Button>
						</>
					) : null}
					{onFork ? (
						<Button
							variant="ghost"
							size="icon-xs"
							aria-label="这一轮之后分叉"
							title="复制到这轮对话为止，另起新会话"
							disabled={forking}
							onClick={() => void fork()}
						>
							{forking ? (
								<Loader2 className="size-3.5 animate-spin" />
							) : (
								<GitFork className="size-3.5" />
							)}
						</Button>
					) : null}
				</div>
			) : null}
		</div>
	);
}

export function Conversation({
	sessionID,
	nodeID,
	messages,
	permissions,
	forms,
	onSend,
	onSendCommand,
	onQueueSend,
	queuedPrompts = [],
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
	interrupting,
	loading,
	streamConnected,
	nodeConnected,
	allowAlways = true,
	hasOlder,
	loadingOlder,
	onLoadOlder,
	directory,
	onOpenFile,
	onFork,
}: ConversationProps) {
	const scrollRef = useRef<HTMLDivElement>(null);
	const stickToBottom = useRef(true);
	// 内容容器的尺寸观察器：图片、Markdown 重排等异步长高时继续贴底。
	const contentObserver = useRef<ResizeObserver | null>(null);
	const olderRequest = useRef(false);
	const scrollAnchor = useRef<{
		sessionID: string;
		firstID: string | undefined;
		scrollHeight: number;
	}>({
		sessionID,
		firstID: messages[0]?.id,
		scrollHeight: 0,
	});
	const [atBottom, setAtBottom] = useState(true);
	const { prefs } = useDisplayPreferences();
	// 被隐藏的工具/思考不再逐条留空行，连续的一段折成一行计数（原生 OpenCode 的做法）。
	const rows = useMemo(
		() =>
			groupProcessRows(messages, (message) =>
				isTurnVisible(message, prefs.toolDisplay, prefs.processDisplay),
			),
		[messages, prefs.toolDisplay, prefs.processDisplay],
	);

	const scrollToBottom = () => {
		const node = scrollRef.current;
		if (!node) return;
		node.scrollTop = node.scrollHeight;
		stickToBottom.current = true;
		setAtBottom(true);
	};

	const requestOlder = useCallback(() => {
		if (!hasOlder || loadingOlder || olderRequest.current) return;
		olderRequest.current = true;
		void onLoadOlder().finally(() => {
			olderRequest.current = false;
		});
	}, [hasOlder, loadingOlder, onLoadOlder]);

	// 切换会话一律从最新一条开始，不继承上一个会话“上翻暂停跟随”的状态。
	useLayoutEffect(() => {
		stickToBottom.current = true;
		setAtBottom(true);
	}, [sessionID]);

	// 内容（含流式文本）变化时在绘制前贴底，避免先闪一帧顶部再滚下去；
	// 依赖 messages 本身而不是条数，流式增量不增加条数也要跟随。
	useLayoutEffect(() => {
		if (!stickToBottom.current) return;
		const node = scrollRef.current;
		if (node) node.scrollTop = node.scrollHeight;
	}, [sessionID, messages, permissions, forms]);

	// 加载更早一页后保持当前视口位置，避免内容从上方插入时跳走。
	useLayoutEffect(() => {
		const node = scrollRef.current;
		if (!node) return;
		const previous = scrollAnchor.current;
		const firstID = messages[0]?.id;
		const scrollHeight = node.scrollHeight;
		if (
			previous.sessionID === sessionID &&
			previous.firstID &&
			firstID &&
			firstID !== previous.firstID &&
			!stickToBottom.current &&
			messages.some((message) => message.id === previous.firstID)
		) {
			node.scrollTop += scrollHeight - previous.scrollHeight;
		}
		scrollAnchor.current = { sessionID, firstID, scrollHeight };
	}, [sessionID, messages, permissions, forms]);

	// jsdom（单测）没有 ResizeObserver；浏览器里用它兜住图片加载后的二次长高。
	const observeContent = useCallback((node: HTMLDivElement | null) => {
		contentObserver.current?.disconnect();
		contentObserver.current = null;
		if (!node || typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(() => {
			const scroller = scrollRef.current;
			if (scroller) scrollAnchor.current.scrollHeight = scroller.scrollHeight;
			if (!stickToBottom.current) return;
			if (scroller) scroller.scrollTop = scroller.scrollHeight;
		});
		observer.observe(node);
		contentObserver.current = observer;
	}, []);
	useEffect(() => () => contentObserver.current?.disconnect(), []);

	return (
		<div className="flex min-h-0 flex-1 flex-col">
			<div
				ref={scrollRef}
				role="log"
				aria-label="对话内容"
				onScroll={(event) => {
					const element = event.currentTarget;
					const nearBottom = element.scrollHeight - element.scrollTop - element.clientHeight < 96;
					stickToBottom.current = nearBottom;
					setAtBottom(nearBottom);
					scrollAnchor.current.scrollHeight = element.scrollHeight;
					if (element.scrollTop <= NEAR_TOP_THRESHOLD) requestOlder();
				}}
				className="min-h-0 flex-1 overflow-y-auto px-4 py-4 md:px-6"
			>
				{loading && messages.length === 0 ? (
					<div className="flex items-center gap-2 text-sm text-muted-foreground">
						<Loader2 className="size-4 animate-spin" /> 正在加载对话
					</div>
				) : messages.length === 0 ? (
					<div className="mx-auto mt-16 max-w-md text-center">
						<div className="mx-auto mb-3 flex size-12 items-center justify-center rounded-2xl bg-muted">
							<MessageSquare className="size-5 text-muted-foreground" />
						</div>
						<h3 className="text-sm font-medium">还没有对话</h3>
						<p className="mt-1 text-xs text-muted-foreground">
							描述任务，Lework 会把它发到该会话的目录里。
						</p>
					</div>
				) : (
					<div ref={observeContent} className={cn(CONTENT_COLUMN, "flex flex-col gap-4")}>
						{hasOlder ? (
							<div className="flex justify-center">
								<Button variant="ghost" size="sm" onClick={requestOlder} disabled={loadingOlder}>
									{loadingOlder ? (
										<Loader2 className="size-3.5 animate-spin" />
									) : (
										<ChevronUp className="size-3.5" />
									)}
									加载更早的消息
								</Button>
							</div>
						) : null}
						{rows.map((row) =>
							row.kind === "process" ? (
								<div key={row.id} className="px-2 text-xs text-muted-foreground">
									{row.label}
								</div>
							) : (
								<MessageTurn
									key={row.message.id}
									message={row.message}
									nodeID={nodeID}
									sessionID={sessionID}
									directory={directory}
									onOpenFile={onOpenFile}
									processDisplay={prefs.processDisplay}
									toolDisplay={prefs.toolDisplay}
									onFork={
										onFork && isTurnFinal(row.message)
											? () => onFork(forkBeforeAt(messages, row.index))
											: undefined
									}
								/>
							),
						)}
					</div>
				)}
			</div>

			{/* 键盘弹出时 composer 需要贴着可视区域底部，并让开 iPhone 的 Home 指示条。 */}
			<div className="border-t bg-background/95 px-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] pt-3 md:px-6 md:pb-3">
				<div className={cn(CONTENT_COLUMN, "space-y-2")}>
					{!atBottom && messages.length > 0 ? (
						<div className="flex justify-end">
							<Button variant="outline" size="sm" onClick={scrollToBottom}>
								回到最新
							</Button>
						</div>
					) : null}
					{/* 长幅面表单/审批卡在固定浮层里滚动，避免把输入框和可操作区域顶出屏幕。 */}
					{forms.length > 0 || permissions.length > 0 ? (
						<div className="max-h-[50vh] space-y-2 overflow-y-auto overscroll-contain">
							{/* 表单需要先回答，放在审批卡之前，顺序与会话页一致。 */}
							{forms.map((form) => (
								<FormCard
									key={form.id}
									form={form}
									disabled={!nodeConnected}
									onSubmit={(answer) => onSubmitForm(form, answer)}
									onCancel={() => onCancelForm(form)}
								/>
							))}
							{permissions.map((permission) => (
								<PermissionCard
									key={permission.id}
									permission={permission}
									disabled={!nodeConnected}
									allowAlways={allowAlways}
									onResolve={onResolvePermission}
								/>
							))}
						</div>
					) : null}
					{queueError ? (
						<div
							role="alert"
							className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
						>
							{queueError}
						</div>
					) : null}
					{queuedPrompts.length > 0 ? (
						<div className="rounded-lg border bg-muted/30 p-2">
							<p className="mb-1 px-1 text-[11px] font-medium text-muted-foreground">
								排队消息 · {queuedPrompts.length}
							</p>
							<div className="space-y-1">
								{queuedPrompts.map((item, index) => {
									const canSendNow =
										index === 0 && (item.status === "paused" || item.status === "failed");
									const canCancel = item.status !== "sending";
									return (
										<div key={item.id} className="flex items-start gap-2 px-1.5 py-1 text-xs">
											<div className="min-w-0 flex-1">
												<div className="break-words text-foreground">
													{item.command_name ? `/${item.command_name} ` : ""}
													{item.text}
												</div>
												<div className="text-[11px] text-muted-foreground">
													{queueStatusLabel(item.status)}
													{item.error ? ` · ${item.error}` : ""}
												</div>
											</div>
											{canSendNow && onSendQueuedNow ? (
												<Button
													variant="ghost"
													size="sm"
													className="h-6 px-2 text-[11px]"
													disabled={!nodeConnected}
													onClick={() => void onSendQueuedNow(item.id)}
												>
													发送
												</Button>
											) : null}
											{canCancel && onCancelQueued ? (
												<Button
													variant="ghost"
													size="sm"
													className="h-6 px-2 text-[11px]"
													onClick={() => void onCancelQueued(item.id)}
												>
													取消
												</Button>
											) : null}
										</div>
									);
								})}
							</div>
						</div>
					) : null}
					<Composer
						onSend={onSend}
						onSendCommand={onSendCommand}
						onQueueSend={onQueueSend}
						busy={running}
						catalog={catalog}
						catalogLoading={catalogLoading}
						resetKey={sessionID}
						onInterrupt={onInterrupt}
						interrupting={interrupting}
						nodeConnected={nodeConnected}
						streamConnected={streamConnected}
					/>
				</div>
			</div>
		</div>
	);
}
