"use client";

import { MarkdownRenderer } from "@lework/app-ui/components/common/MarkdownRenderer";
import { Button } from "@lework/ui/components/ui/button";
import { cn } from "@lework/ui/lib/utils";
import { ChevronUp, Loader2, MessageSquare } from "lucide-react";
import { useEffect, useRef } from "react";
import type { FormAnswerValue, Message, PendingForm, PermissionRequest } from "../types";
import { Composer } from "./composer";
import { FormCard } from "./form-card";
import { PermissionCard } from "./permission-card";
import { ToolCardList } from "./tool-call/tool-card";

interface ConversationProps {
	sessionID: string;
	messages: Message[];
	permissions: PermissionRequest[];
	forms: PendingForm[];
	onSend: (text: string, files: File[]) => Promise<void>;
	onInterrupt: () => Promise<void>;
	onSubmitForm: (form: PendingForm, answer: Record<string, FormAnswerValue>) => Promise<void>;
	onCancelForm: (form: PendingForm) => Promise<void>;
	onResolvePermission: (
		permission: PermissionRequest,
		decision: "once" | "always" | "reject",
	) => Promise<void>;
	sending: boolean;
	interrupting: boolean;
	loading: boolean;
	/** SSE 事件流是否在线；只影响提示文案，不影响能否发送。 */
	streamConnected: boolean;
	/** 节点是否在线决定请求能否成功，是真正的发送开关。 */
	nodeConnected: boolean;
	hasOlder: boolean;
	loadingOlder: boolean;
	onLoadOlder: () => Promise<void>;
}

function roleLabel(role: string): string {
	if (role === "user") return "You";
	if (role === "assistant") return "Assistant";
	if (role === "idle") return "Run";
	return role;
}

function MessageTurn({ message }: { message: Message }) {
	if (message.role === "user") {
		return (
			<div className="ml-auto max-w-[85%] rounded-2xl rounded-br-sm bg-primary px-4 py-3 text-[15px] text-primary-foreground shadow-sm md:text-sm">
				<div className="mb-1 text-[10px] font-medium uppercase tracking-wider text-primary-foreground/60">
					You
				</div>
				<div className="whitespace-pre-wrap leading-relaxed">{message.text}</div>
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
					className={cn("size-1.5 rounded-full", failed ? "bg-destructive" : "bg-emerald-500")}
				/>
				{failed ? message.error?.message || "Run failed" : "Run finished"}
				{message.outcome && !failed ? <span className="font-mono">{message.outcome}</span> : null}
			</div>
		);
	}

	return (
		<div className="max-w-[92%] space-y-2">
			<div className="flex items-center gap-2">
				<span className="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">
					{roleLabel(message.role)}
				</span>
				{message.finish ? (
					<span className="rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
						{message.finish}
					</span>
				) : null}
			</div>
			{message.text ? (
				<div className="rounded-2xl rounded-tl-sm border bg-card px-4 py-3 text-[15px] leading-relaxed shadow-sm md:text-sm">
					<MarkdownRenderer
						content={message.text}
						className="[&_p:not(:first-child)]:mt-3 [&_p]:my-0"
					/>
				</div>
			) : null}
			{message.parts?.length ? <ToolCardList parts={message.parts} /> : null}
			{message.error ? (
				<div className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive">
					{message.error.message}
				</div>
			) : null}
		</div>
	);
}

export function Conversation({
	sessionID,
	messages,
	permissions,
	forms,
	onSend,
	onInterrupt,
	onSubmitForm,
	onCancelForm,
	onResolvePermission,
	interrupting,
	loading,
	streamConnected,
	nodeConnected,
	hasOlder,
	loadingOlder,
	onLoadOlder,
}: ConversationProps) {
	const scrollRef = useRef<HTMLDivElement>(null);
	const stickToBottom = useRef(true);

	// biome-ignore lint/correctness/useExhaustiveDependencies: new items should scroll to bottom
	useEffect(() => {
		if (!stickToBottom.current) return;
		const node = scrollRef.current;
		if (node) node.scrollTop = node.scrollHeight;
	}, [messages.length, permissions.length, forms.length]);

	return (
		<div className="flex min-h-0 flex-1 flex-col">
			<div
				ref={scrollRef}
				onScroll={(event) => {
					const element = event.currentTarget;
					stickToBottom.current =
						element.scrollHeight - element.scrollTop - element.clientHeight < 96;
				}}
				className="min-h-0 flex-1 overflow-y-auto px-4 py-4 md:px-6"
			>
				{loading && messages.length === 0 ? (
					<div className="flex items-center gap-2 text-sm text-muted-foreground">
						<Loader2 className="size-4 animate-spin" /> Loading conversation
					</div>
				) : messages.length === 0 ? (
					<div className="mx-auto mt-16 max-w-md text-center">
						<div className="mx-auto mb-3 flex size-12 items-center justify-center rounded-2xl bg-muted">
							<MessageSquare className="size-5 text-muted-foreground" />
						</div>
						<h3 className="text-sm font-medium">No turns yet</h3>
						<p className="mt-1 text-xs text-muted-foreground">
							Describe the task. Lework sends it to OpenCode in this session's directory.
						</p>
					</div>
				) : (
					<div className="mx-auto flex max-w-3xl flex-col gap-4">
						{hasOlder ? (
							<div className="flex justify-center">
								<Button
									variant="ghost"
									size="sm"
									onClick={() => void onLoadOlder()}
									disabled={loadingOlder}
								>
									{loadingOlder ? (
										<Loader2 className="size-3.5 animate-spin" />
									) : (
										<ChevronUp className="size-3.5" />
									)}
									Load earlier messages
								</Button>
							</div>
						) : null}
						{messages.map((message) => (
							<MessageTurn key={message.id} message={message} />
						))}
					</div>
				)}
			</div>

			{/* 键盘弹出时 composer 需要贴着可视区域底部，并让开 iPhone 的 Home 指示条。 */}
			<div className="border-t bg-background/95 px-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] pt-3 md:px-6 md:pb-3">
				<div className="mx-auto max-w-3xl space-y-2">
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
							onResolve={onResolvePermission}
						/>
					))}
					<Composer
						onSend={onSend}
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
