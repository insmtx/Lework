"use client";

import type { Catalog, PromptSkill } from "@lework/api";
import { applyCommandToken, parseCommand, parseSkillMentions, skillToken } from "@lework/api";
import { Button } from "@lework/ui/components/ui/button";
import { Textarea } from "@lework/ui/components/ui/textarea";
import { ArrowUp, Loader2, Paperclip, Square, X } from "lucide-react";
import type * as React from "react";
import { useEffect, useRef, useState } from "react";
import { SkillCommandPicker } from "./skill-command-picker";

const DRAFT_PREFIX = "lework-draft:";

function readDraft(key?: string): string {
	if (!key || typeof window === "undefined") return "";
	try {
		return window.localStorage.getItem(DRAFT_PREFIX + key) ?? "";
	} catch {
		return "";
	}
}

function writeDraft(key: string | undefined, value: string): void {
	if (!key) return;
	try {
		if (value) window.localStorage.setItem(DRAFT_PREFIX + key, value);
		else window.localStorage.removeItem(DRAFT_PREFIX + key);
	} catch {
		// 隐私模式下写不进去，本次输入照常可用。
	}
}

export interface ComposerProps {
	onSend: (text: string, files: File[], skills?: PromptSkill[]) => Promise<void>;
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
	catalog?: Catalog;
	catalogLoading?: boolean;
	onSendCommand?: (name: string, text: string, files: File[]) => Promise<void>;
}

export function Composer({
	onSend,
	disabled,
	disabledReason,
	placeholder = "让 Agent 构建、解释或修复…",
	sendLabel,
	textareaLabel,
	resetKey,
	onInterrupt,
	interrupting,
	nodeConnected,
	streamConnected,
	catalog,
	catalogLoading,
	onSendCommand,
}: ComposerProps): React.ReactElement {
	const [text, setText] = useState("");
	const [files, setFiles] = useState<File[]>([]);
	const [error, setError] = useState<string | null>(null);
	const [sending, setSending] = useState(false);
	const fileInputRef = useRef<HTMLInputElement>(null);
	const textareaRef = useRef<HTMLTextAreaElement>(null);
	const blocked = disabled || nodeConnected === false;

	// 切换会话时丢弃已选附件，避免把上一个会话的文件传进新会话目录；
	// 文字按会话恢复草稿（附件是 File 对象，不落盘）。
	// 顺带聚焦输入框：进入页面或换会话后可以直接打字，不用先点一下。
	useEffect(() => {
		setFiles([]);
		setText(readDraft(resetKey));
		textareaRef.current?.focus();
	}, [resetKey]);

	const submit = async () => {
		const value = text.trim();
		if ((!value && files.length === 0) || sending) return;
		setError(null);
		setSending(true);
		try {
			const parsed = onSendCommand ? parseCommand(value, catalog?.commands ?? []) : null;
			if (parsed) await onSendCommand?.(parsed.name, parsed.rest, files);
			else {
				const skills = parseSkillMentions(value, catalog?.skills ?? []);
				if (skills.length) await onSend(value, files, skills);
				else await onSend(value, files);
			}
			setText("");
			setFiles([]);
			writeDraft(resetKey, "");
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法发送消息");
		} finally {
			setSending(false);
		}
	};

	const insertSkill = (id: string) => {
		const area = textareaRef.current;
		const start = area?.selectionStart ?? text.length;
		const end = area?.selectionEnd ?? text.length;
		const before = text.slice(0, start);
		const separator = before === "" || /\s$/.test(before) ? "" : " ";
		const next = `${before}${separator}${skillToken(id)}${text.slice(end)}`;
		const caret = before.length + separator.length + skillToken(id).length;
		setText(next);
		writeDraft(resetKey, next);
		requestAnimationFrame(() => {
			textareaRef.current?.focus();
			textareaRef.current?.setSelectionRange(caret, caret);
		});
	};

	const insertCommand = (name: string) => {
		const next = applyCommandToken(text, name, catalog?.commands ?? []);
		setText(next);
		writeDraft(resetKey, next);
		requestAnimationFrame(() => textareaRef.current?.focus());
	};

	return (
		<>
			{error ? (
				<div className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive">
					{error}
				</div>
			) : null}
			<div className="rounded-xl border bg-card p-3 shadow-sm focus-within:ring-2 focus-within:ring-ring/40">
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
					<div className="space-y-1 px-1 pb-1">
						<div className="flex flex-wrap gap-1.5">
							{files.map((file, index) => (
								<span
									key={`${file.name}-${index}`}
									className="inline-flex items-center gap-1 rounded-md bg-muted px-2 py-1 text-[11px] text-muted-foreground"
								>
									<span className="max-w-40 truncate">{file.name}</span>
									<button
										type="button"
										aria-label={`移除 ${file.name}`}
										onClick={() => setFiles((current) => current.filter((_, i) => i !== index))}
									>
										<X className="size-3" />
									</button>
								</span>
							))}
						</div>
						<p className="text-[11px] text-muted-foreground">附件不会保存为草稿。</p>
					</div>
				) : null}
				<Textarea
					ref={textareaRef}
					value={text}
					onChange={(event) => {
						setText(event.target.value);
						writeDraft(resetKey, event.target.value);
					}}
					onKeyDown={(event) => {
						if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
							event.preventDefault();
							void submit();
						}
					}}
					placeholder={placeholder}
					className="min-h-24 resize-none border-0 bg-transparent px-2 py-1 text-[15px] leading-[1.6] shadow-none focus-visible:ring-0"
					disabled={blocked}
					aria-label={textareaLabel}
				/>
				<div className="flex items-center justify-between gap-2 px-1">
					<div className="flex min-w-0 items-center gap-1">
						<Button
							variant="ghost"
							size="icon-sm"
							onClick={() => fileInputRef.current?.click()}
							disabled={blocked}
							aria-label="添加附件"
						>
							<Paperclip className="size-4" />
						</Button>
						<SkillCommandPicker
							catalog={catalog}
							loading={catalogLoading}
							disabled={blocked}
							onPickCommand={insertCommand}
							onPickSkill={insertSkill}
						/>
						<span className="truncate text-[11px] text-muted-foreground">
							{disabledReason ? (
								disabledReason
							) : nodeConnected === false ? (
								"节点离线，无法发送"
							) : streamConnected === false ? (
								"实时更新已暂停 · 仍可发送"
							) : disabled ? (
								"当前无法发送"
							) : (
								<span className="hidden md:inline">Enter 发送 · Shift+Enter 换行</span>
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
								title="中断当前执行"
							>
								{interrupting ? (
									<Loader2 className="size-3.5 animate-spin" />
								) : (
									<Square className="size-3 fill-current" />
								)}
								<span className="hidden md:inline">中断</span>
							</Button>
						) : null}
						<Button
							size="icon"
							className="size-8"
							onClick={() => void submit()}
							disabled={sending || (!text.trim() && files.length === 0) || blocked}
							aria-label={sendLabel ?? "发送"}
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
