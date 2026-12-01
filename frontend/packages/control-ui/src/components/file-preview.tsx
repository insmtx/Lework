"use client";

import { Button } from "@lework/ui/components/ui/button";
import { ChevronLeft, Download, FileText, Square, Volume2 } from "lucide-react";
import type { FileReadResult } from "../types";
import { useSpeech } from "../use-speech";
import { formatBytes } from "./file-paths";

export function FilePreview({ file, onBack }: { file: FileReadResult; onBack?: () => void }) {
	const speech = useSpeech({
		key: file.path,
		text: file.encoding === "utf-8" ? file.content : "",
		done: true,
		markdown: /\.(md|markdown|mdx)$/i.test(file.path),
	});
	const canSpeak = file.encoding === "utf-8" && file.content !== "";

	return (
		<div className="flex h-full flex-col">
			<div className="flex items-center gap-2 border-b px-3 py-2">
				{onBack ? (
					<Button variant="ghost" size="icon-xs" onClick={onBack} aria-label="返回文件列表">
						<ChevronLeft className="size-4" />
					</Button>
				) : null}
				<code className="min-w-0 flex-1 truncate text-xs">{file.path}</code>
				<span className="text-[11px] text-muted-foreground">{formatBytes(file.size)}</span>
				{canSpeak ? (
					<Button
						variant="ghost"
						size="icon-xs"
						aria-label={speech.speaking ? "停止朗读" : "朗读此文件"}
						onClick={speech.toggle}
					>
						{speech.speaking ? <Square className="size-3.5" /> : <Volume2 className="size-3.5" />}
					</Button>
				) : null}
				{file.encoding === "base64" && !file.truncated ? (
					<a
						className="inline-flex h-7 items-center gap-1 rounded-md border px-2 text-xs hover:bg-muted"
						href={`data:application/octet-stream;base64,${file.content}`}
						download={file.path.split("/").pop() || "download"}
					>
						<Download className="size-3" /> 下载
					</a>
				) : null}
			</div>
			{file.truncated ? (
				<div className="border-b border-[var(--lework-warning-border)] bg-[var(--lework-warning-soft)] px-3 py-1.5 text-[11px] text-[var(--lework-warning)]">
					仅显示文件前 512 KiB。
				</div>
			) : null}
			{file.encoding === "utf-8" ? (
				<pre className="min-h-0 flex-1 overflow-auto whitespace-pre-wrap break-words bg-background p-4 font-mono text-xs leading-relaxed">
					{file.content}
				</pre>
			) : (
				<div className="m-auto p-6 text-center text-sm text-muted-foreground">
					<FileText className="mx-auto mb-2 size-8 opacity-50" />
					二进制文件（{formatBytes(file.size)}）
				</div>
			)}
		</div>
	);
}
