"use client";

import { Button } from "@lework/ui/components/ui/button";
import { Textarea } from "@lework/ui/components/ui/textarea";
import { ArrowUp, Loader2, Paperclip, Square, X } from "lucide-react";
import type * as React from "react";
import { useEffect, useRef, useState } from "react";

export interface ComposerProps {
	onSend: (text: string, files: File[]) => Promise<void>;
	disabled?: boolean;
	disabledReason?: string;
	placeholder?: string;
	sendLabel?: string;
	textareaLabel?: string;
	resetKey?: string;
	onInterrupt?: () => void | Promise<void>;
	interrupting?: boolean;
	nodeConnected?: boolean;
	streamConnected?: boolean;
	autoFocus?: boolean;
}

export function Composer({
	onSend,
	disabled,
	disabledReason,
	placeholder = "Ask OpenCode to build, explain, or fix something…",
	sendLabel,
	textareaLabel,
	resetKey,
	onInterrupt,
	interrupting,
	nodeConnected,
	streamConnected,
	autoFocus,
}: ComposerProps): React.ReactElement {
	const [text, setText] = useState("");
	const [files, setFiles] = useState<File[]>([]);
	const [error, setError] = useState<string | null>(null);
	const [sending, setSending] = useState(false);
	const fileInputRef = useRef<HTMLInputElement>(null);
	const blocked = disabled || nodeConnected === false;

	// 切换会话时丢弃已选附件，避免把上一个会话的文件传进新会话目录。
	useEffect(() => setFiles([]), [resetKey]);

	const submit = async () => {
		const value = text.trim();
		if ((!value && files.length === 0) || sending) return;
		setError(null);
		setSending(true);
		try {
			await onSend(value, files);
			setText("");
			setFiles([]);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "Unable to send prompt");
		} finally {
			setSending(false);
		}
	};

	return (
		<>
			{error ? (
				<div className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive">
					{error}
				</div>
			) : null}
			<div className="rounded-xl border bg-card p-2 shadow-sm focus-within:ring-2 focus-within:ring-ring/40">
				<input
					ref={fileInputRef}
					type="file"
					multiple
					data-testid="attachment-input"
					className="hidden"
					onChange={(event) => {
						setFiles((current) => [...current, ...Array.from(event.target.files ?? [])]);
						event.target.value = "";
					}}
				/>
				{files.length > 0 ? (
					<div className="flex flex-wrap gap-1.5 px-1 pb-1">
						{files.map((file, index) => (
							<span
								key={`${file.name}-${index}`}
								className="inline-flex items-center gap-1 rounded-md bg-muted px-2 py-1 text-[11px] text-muted-foreground"
							>
								<span className="max-w-40 truncate">{file.name}</span>
								<button
									type="button"
									aria-label={`Remove ${file.name}`}
									onClick={() => setFiles((current) => current.filter((_, i) => i !== index))}
								>
									<X className="size-3" />
								</button>
							</span>
						))}
					</div>
				) : null}
				<Textarea
					value={text}
					onChange={(event) => setText(event.target.value)}
					onKeyDown={(event) => {
						if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
							event.preventDefault();
							void submit();
						}
					}}
					placeholder={placeholder}
					className="min-h-14 resize-none border-0 bg-transparent px-2 py-1 text-base shadow-none focus-visible:ring-0 md:text-sm"
					disabled={blocked}
					aria-label={textareaLabel}
					autoFocus={autoFocus}
				/>
				<div className="flex items-center justify-between gap-2 px-1">
					<div className="flex min-w-0 items-center gap-1">
						<Button
							variant="ghost"
							size="icon-sm"
							onClick={() => fileInputRef.current?.click()}
							disabled={blocked}
							aria-label="Attach files"
						>
							<Paperclip className="size-4" />
						</Button>
						<span className="truncate text-[10px] text-muted-foreground">
							{disabledReason ? (
								disabledReason
							) : nodeConnected === false ? (
								"Node offline — cannot send"
							) : streamConnected === false ? (
								"Live updates paused · sending still works"
							) : disabled ? (
								"Cannot send right now"
							) : (
								<span className="hidden md:inline">Enter to send · Shift+Enter for newline</span>
							)}
						</span>
					</div>
					<div className="flex gap-1.5">
						{onInterrupt ? (
							<Button
								variant="ghost"
								size="sm"
								onClick={() => void onInterrupt()}
								disabled={interrupting || blocked}
								title="Interrupt the current run"
							>
								{interrupting ? (
									<Loader2 className="size-3.5 animate-spin" />
								) : (
									<Square className="size-3 fill-current" />
								)}
								<span className="hidden md:inline">Interrupt</span>
							</Button>
						) : null}
						<Button
							size="icon"
							className="size-9 md:size-8"
							onClick={() => void submit()}
							disabled={sending || (!text.trim() && files.length === 0) || blocked}
							aria-label={sendLabel ?? "Send prompt"}
						>
							{sending ? (
								<Loader2 className="size-4 animate-spin" />
							) : (
								<ArrowUp className="size-4" />
							)}
						</Button>
					</div>
				</div>
			</div>
		</>
	);
}
