"use client";

import type { Catalog, PromptSkill } from "@lework/api";
import {
	applyCommandToken,
	applySlashMenuItem,
	findSlashMenuTrigger,
	matchingSlashMenuItems,
	parseCommand,
	parseSkillMentions,
	type SlashMenuItem,
	type SlashMenuTrigger,
	skillToken,
} from "@lework/api";
import { Button } from "@lework/ui/components/ui/button";
import { Textarea } from "@lework/ui/components/ui/textarea";
import { cn } from "@lework/ui/lib/utils";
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
	/** busy 表示会话正在执行，提交时显示「立即发送 / 排队发送」双按钮。 */
	busy?: boolean;
	/** onQueueSend 接收命令解析后的正文、命令名与技能引用，由调用方上传附件并入队。 */
	onQueueSend?: (
		text: string,
		files: File[],
		skills?: PromptSkill[],
		commandName?: string,
	) => Promise<void>;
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
	busy,
	onQueueSend,
}: ComposerProps): React.ReactElement {
	const [text, setText] = useState("");
	const [files, setFiles] = useState<File[]>([]);
	const [error, setError] = useState<string | null>(null);
	const [dragActive, setDragActive] = useState(false);
	const [sendingMode, setSendingMode] = useState<"send" | "queue" | null>(null);
	const sending = sendingMode !== null;
	const [menuTrigger, setMenuTrigger] = useState<SlashMenuTrigger | null>(null);
	const [menuIndex, setMenuIndex] = useState(0);
	const dismissedStartRef = useRef<number | null>(null);
	const fileInputRef = useRef<HTMLInputElement>(null);
	const textareaRef = useRef<HTMLTextAreaElement>(null);
	const blocked = disabled || nodeConnected === false;
	const hasCatalogItems = Boolean(
		catalog && (catalog.skills.length > 0 || catalog.commands.length > 0),
	);
	const menuItems = menuTrigger ? matchingSlashMenuItems(catalog, menuTrigger) : [];

	const syncMenu = (nextText: string, caret: number) => {
		if (!hasCatalogItems) {
			setMenuTrigger(null);
			return;
		}
		const next = findSlashMenuTrigger(nextText, caret);
		if (next && dismissedStartRef.current === next.start) {
			setMenuTrigger(null);
			return;
		}
		if (dismissedStartRef.current !== null) {
			const char = nextText[dismissedStartRef.current] ?? "";
			if (char !== "@" && char !== "/") dismissedStartRef.current = null;
		}
		setMenuTrigger(next);
	};

	const pickMenuItem = (item: SlashMenuItem) => {
		if (!menuTrigger) return;
		const next = applySlashMenuItem(text, menuTrigger, item);
		setText(next.text);
		writeDraft(resetKey, next.text);
		setMenuTrigger(null);
		dismissedStartRef.current = null;
		requestAnimationFrame(() => {
			textareaRef.current?.focus();
			textareaRef.current?.setSelectionRange(next.caret, next.caret);
		});
	};

	useEffect(() => {
		setMenuIndex(0);
	}, [menuTrigger?.kind, menuTrigger?.query, menuTrigger?.start]);

	// 切换会话时丢弃已选附件，避免把上一个会话的文件传进新会话目录；
	// 文字按会话恢复草稿（附件是 File 对象，不落盘）。
	// 顺带聚焦输入框：进入页面或换会话后可以直接打字，不用先点一下。
	useEffect(() => {
		setFiles([]);
		setDragActive(false);
		setText(readDraft(resetKey));
		setMenuTrigger(null);
		setMenuIndex(0);
		dismissedStartRef.current = null;
		textareaRef.current?.focus();
	}, [resetKey]);

	// 禁用或掉线时输入框不可编辑，候选也会写草稿，一并关掉。
	useEffect(() => {
		if (!blocked) return;
		setMenuTrigger(null);
		dismissedStartRef.current = null;
	}, [blocked]);

	const submit = async (mode: "send" | "queue" = "send") => {
		const value = text.trim();
		if ((!value && files.length === 0) || sending) return;
		setError(null);
		setSendingMode(mode);
		try {
			const parsed =
				mode === "queue" || onSendCommand ? parseCommand(value, catalog?.commands ?? []) : null;
			const skills = parsed ? [] : parseSkillMentions(value, catalog?.skills ?? []);
			if (mode === "queue") {
				await onQueueSend?.(
					parsed ? parsed.rest : value,
					files,
					skills.length ? skills : undefined,
					parsed?.name,
				);
			} else if (parsed && onSendCommand) {
				await onSendCommand(parsed.name, parsed.rest, files);
			} else if (skills.length) {
				await onSend(value, files, skills);
			} else {
				await onSend(value, files);
			}
			setText("");
			setFiles([]);
			setMenuTrigger(null);
			dismissedStartRef.current = null;
			writeDraft(resetKey, "");
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法发送消息");
		} finally {
			setSendingMode(null);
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

	const hasFileDrag = (event: React.DragEvent) =>
		Array.from(event.dataTransfer?.types ?? []).includes("Files");

	const dropFiles = (dropped: File[]) => {
		if (dropped.length) setFiles((current) => [...current, ...dropped]);
	};

	const handleDragOver = (event: React.DragEvent<HTMLDivElement>) => {
		if (!hasFileDrag(event)) return;
		event.preventDefault();
		if (blocked) return;
		setDragActive(true);
	};

	const handleDragLeave = (event: React.DragEvent<HTMLDivElement>) => {
		if (event.currentTarget.contains(event.relatedTarget as Node | null)) return;
		setDragActive(false);
	};

	const handleDrop = (event: React.DragEvent<HTMLDivElement>) => {
		if (!hasFileDrag(event)) return;
		event.preventDefault();
		setDragActive(false);
		if (blocked) return;
		dropFiles(Array.from(event.dataTransfer.files ?? []));
	};

	return (
		<>
			{error ? (
				<div className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive">
					{error}
				</div>
			) : null}
			{/* biome-ignore lint/a11y/noStaticElementInteractions: 输入框卡片需要承接文件拖拽，内部含输入框与按钮，不能整体作为交互元素。 */}
			<div
				data-testid="composer-dropzone"
				onDragOver={handleDragOver}
				onDragLeave={handleDragLeave}
				onDrop={handleDrop}
				className={cn(
					"relative rounded-xl border bg-card p-3 shadow-sm focus-within:ring-2 focus-within:ring-ring/40",
					dragActive && "border-primary",
				)}
			>
				{dragActive ? (
					<div className="pointer-events-none absolute inset-0 z-10 flex items-center justify-center rounded-xl border-2 border-dashed border-primary bg-background/80 text-sm font-medium text-primary">
						松开添加附件
					</div>
				) : null}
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
				<div className="relative">
					{menuTrigger ? (
						<div className="absolute bottom-full left-0 right-0 z-20 mb-1 max-h-64 overflow-y-auto rounded-lg border bg-popover p-1 shadow-md">
							<p className="px-2 py-1 text-[11px] text-muted-foreground">
								{menuTrigger.kind === "command" ? "命令" : "技能"}
							</p>
							{menuItems.length === 0 ? (
								<p className="px-2 py-2 text-[11px] text-muted-foreground">没有匹配项</p>
							) : (
								<div role="listbox" aria-label={menuTrigger.kind === "command" ? "命令" : "技能"}>
									{menuItems.map((item, index) => (
										<button
											key={item.key}
											type="button"
											role="option"
											aria-selected={index === menuIndex}
											className={cn(
												"flex w-full items-baseline gap-2 rounded-md px-2 py-1.5 text-left text-xs",
												index === menuIndex ? "bg-muted" : "hover:bg-muted/60",
											)}
											onMouseDown={(event) => {
												event.preventDefault();
												pickMenuItem(item);
											}}
											onMouseEnter={() => setMenuIndex(index)}
										>
											<span className="font-mono">{item.label}</span>
											{item.description ? (
												<span className="truncate text-[11px] text-muted-foreground">
													{item.description}
												</span>
											) : null}
										</button>
									))}
								</div>
							)}
						</div>
					) : null}
					<Textarea
						ref={textareaRef}
						value={text}
						onChange={(event) => {
							const next = event.target.value;
							setText(next);
							writeDraft(resetKey, next);
							syncMenu(next, event.target.selectionStart ?? next.length);
						}}
						onSelect={(event) =>
							syncMenu(
								event.currentTarget.value,
								event.currentTarget.selectionStart ?? event.currentTarget.value.length,
							)
						}
						onKeyDown={(event) => {
							const composing = event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229;
							if (menuTrigger && !composing) {
								if (event.key === "ArrowDown" || event.key === "ArrowUp") {
									if (menuItems.length > 0) {
										event.preventDefault();
										const direction = event.key === "ArrowDown" ? 1 : -1;
										setMenuIndex(
											(current) => (current + direction + menuItems.length) % menuItems.length,
										);
										return;
									}
								}
								if ((event.key === "Enter" && !event.shiftKey) || event.key === "Tab") {
									const item = menuItems[menuIndex];
									if (item) {
										event.preventDefault();
										pickMenuItem(item);
										return;
									}
								}
								if (event.key === "Escape") {
									event.preventDefault();
									dismissedStartRef.current = menuTrigger.start;
									setMenuTrigger(null);
									return;
								}
							}
							if (composing && (event.key === "Enter" || event.key === "Tab")) return;
							if (event.key === "Enter" && !event.shiftKey) {
								event.preventDefault();
								void submit();
							}
						}}
						placeholder={placeholder}
						className="max-h-48 min-h-24 resize-none overflow-y-auto border-0 bg-transparent px-2 py-1 text-[15px] leading-[1.6] shadow-none focus-visible:ring-0"
						disabled={blocked}
						aria-label={textareaLabel}
					/>
				</div>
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
						{busy && onQueueSend ? (
							<>
								<Button
									variant="outline"
									size="sm"
									className="h-8 px-2.5 text-xs"
									onClick={() => void submit("queue")}
									disabled={sending || (!text.trim() && files.length === 0) || blocked}
								>
									{sendingMode === "queue" ? <Loader2 className="size-3.5 animate-spin" /> : null}
									排队发送
								</Button>
								<Button
									size="sm"
									className="h-8 px-2.5 text-xs"
									onClick={() => void submit("send")}
									disabled={sending || (!text.trim() && files.length === 0) || blocked}
								>
									{sendingMode === "send" ? <Loader2 className="size-3.5 animate-spin" /> : null}
									立即发送
								</Button>
							</>
						) : (
							<Button
								size="icon"
								className="size-8"
								onClick={() => void submit("send")}
								disabled={sending || (!text.trim() && files.length === 0) || blocked}
								aria-label={sendLabel ?? "发送"}
							>
								{sending ? (
									<Loader2 className="size-4 animate-spin" />
								) : (
									<ArrowUp className="size-4" />
								)}
							</Button>
						)}
					</div>
				</div>
			</div>
		</>
	);
}
