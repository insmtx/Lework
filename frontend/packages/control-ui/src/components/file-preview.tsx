"use client";

import { MAX_FILE_PREVIEW_BYTES } from "@lework/api";
import { HighlightedCode } from "@lework/app-ui/components/common/HighlightedCode";
import { MarkdownRenderer } from "@lework/app-ui/components/common/MarkdownRenderer";
import { ZoomableImage } from "@lework/app-ui/components/common/ZoomableImage";
import { Button } from "@lework/ui/components/ui/button";
import { Check, ChevronLeft, Copy, Download, FileText, Square, Volume2 } from "lucide-react";
import { useState } from "react";
import type { FileReadResult } from "../types";
import { useSpeech } from "../use-speech";
import { formatBytes } from "./file-paths";

type MediaKind = "image" | "pdf" | "audio" | "video";

const IMAGE_MIME: Record<string, string> = {
	png: "image/png",
	jpg: "image/jpeg",
	jpeg: "image/jpeg",
	gif: "image/gif",
	webp: "image/webp",
	svg: "image/svg+xml",
	bmp: "image/bmp",
	ico: "image/x-icon",
	avif: "image/avif",
};

const AUDIO_MIME: Record<string, string> = {
	mp3: "audio/mpeg",
	wav: "audio/wav",
	ogg: "audio/ogg",
	m4a: "audio/mp4",
	flac: "audio/flac",
};

const VIDEO_MIME: Record<string, string> = {
	mp4: "video/mp4",
	webm: "video/webm",
	mov: "video/quicktime",
	m4v: "video/x-m4v",
};

function mediaOf(path: string): { kind: MediaKind; mime: string } | null {
	const match = /\.([A-Za-z0-9]+)$/.exec(path);
	const ext = match?.[1]?.toLowerCase();
	if (!ext) return null;
	const image = IMAGE_MIME[ext];
	if (image) return { kind: "image", mime: image };
	const audio = AUDIO_MIME[ext];
	if (audio) return { kind: "audio", mime: audio };
	const video = VIDEO_MIME[ext];
	if (video) return { kind: "video", mime: video };
	if (ext === "pdf") return { kind: "pdf", mime: "application/pdf" };
	return null;
}

/** 媒体走流式下载预览；文件树据此只探测大小，不把内容读进内存。 */
export function isStreamedMedia(path: string): boolean {
	return mediaOf(path) !== null;
}

export function FilePreview({
	file,
	sourceHref,
	onBack,
	downloadUrl,
}: {
	file: FileReadResult;
	/** 朗读提示条跳回该文件的地址；工作区文件树会传，独立预览可省略。 */
	sourceHref?: string;
	onBack?: () => void;
	/** 整份下载地址；没有时退回 data URI（仅完整二进制）。 */
	downloadUrl?: string;
}) {
	const canSpeak = file.encoding === "utf-8" && file.content !== "";
	const speech = useSpeech({
		key: file.path,
		text: file.encoding === "utf-8" ? file.content : "",
		done: true,
		markdown: /\.(md|markdown|mdx)$/i.test(file.path),
		source:
			canSpeak && sourceHref
				? { href: sourceHref, label: file.path.split("/").pop() || file.path }
				: undefined,
	});
	const markdown = /\.(md|markdown|mdx)$/i.test(file.path);
	const media = mediaOf(file.path);
	const tooLarge = file.size > MAX_FILE_PREVIEW_BYTES;
	const completeBinary = file.encoding === "base64" && !file.truncated;
	// 媒体优先走流式下载地址：预览读取只用来拿大小。
	const source = media
		? (downloadUrl ?? (completeBinary ? `data:${media.mime};base64,${file.content}` : undefined))
		: undefined;
	// 只有真被截断且没有完整来源时才提示，避免大图完整显示却挂着截断警告。
	const showsTruncated = !tooLarge && file.truncated && (file.encoding === "utf-8" || !source);
	const downloadHref =
		downloadUrl ??
		(completeBinary ? `data:application/octet-stream;base64,${file.content}` : undefined);
	const fileName = file.path.split("/").pop() || file.path;
	const [copied, setCopied] = useState(false);
	const copyContent = async () => {
		await navigator.clipboard.writeText(file.content);
		setCopied(true);
		window.setTimeout(() => setCopied(false), 1400);
	};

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
				{canSpeak ? (
					<Button
						variant="ghost"
						size="icon-xs"
						aria-label={copied ? "已复制文件内容" : "复制文件内容"}
						onClick={() => void copyContent()}
					>
						{copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
					</Button>
				) : null}
				{downloadHref ? (
					<a
						className="inline-flex h-7 items-center gap-1 rounded-md border px-2 text-xs hover:bg-muted"
						href={downloadHref}
						download={fileName}
					>
						<Download className="size-3" /> 下载
					</a>
				) : null}
			</div>
			{showsTruncated ? (
				<div className="border-b border-[var(--lework-warning-border)] bg-[var(--lework-warning-soft)] px-3 py-1.5 text-[11px] text-[var(--lework-warning)]">
					仅显示文件前 50 MB。
				</div>
			) : null}
			{tooLarge ? (
				<div className="m-auto p-6 text-center text-sm text-muted-foreground">
					<FileText className="mx-auto mb-2 size-8 opacity-50" />
					文件超过 50 MB，无法预览，请下载后查看。
				</div>
			) : markdown && file.encoding === "utf-8" ? (
				<div className="min-h-0 flex-1 overflow-auto p-4">
					<MarkdownRenderer
						content={file.content}
						className="markdown-body text-sm leading-relaxed"
					/>
				</div>
			) : media?.kind === "image" && source ? (
				<ZoomableImage src={source} alt={fileName} className="min-h-0 flex-1" />
			) : media?.kind === "pdf" && source ? (
				<iframe className="min-h-0 w-full flex-1 border-0" src={source} title={fileName} />
			) : media?.kind === "audio" && source ? (
				<div className="m-auto w-full max-w-md p-6">
					{/* biome-ignore lint/a11y/useMediaCaption: 用户打开的是任意媒体文件，没有可用的字幕轨。 */}
					<audio controls src={source} className="w-full" />
				</div>
			) : media?.kind === "video" && source ? (
				<div className="m-auto max-h-full max-w-full p-4">
					{/* biome-ignore lint/a11y/useMediaCaption: 用户打开的是任意媒体文件，没有可用的字幕轨。 */}
					<video controls src={source} className="max-h-full max-w-full" />
				</div>
			) : media && !source ? (
				<div className="m-auto p-6 text-center text-sm text-muted-foreground">
					<FileText className="mx-auto mb-2 size-8 opacity-50" />
					文件过大，无法预览，请下载后查看。
				</div>
			) : file.encoding === "utf-8" ? (
				<HighlightedCode
					path={file.path}
					code={file.content}
					className="min-h-0 flex-1 overflow-auto whitespace-pre-wrap break-words bg-background p-4 font-mono text-xs leading-relaxed"
				/>
			) : (
				<div className="m-auto p-6 text-center text-sm text-muted-foreground">
					<FileText className="mx-auto mb-2 size-8 opacity-50" />
					二进制文件（{formatBytes(file.size)}）
				</div>
			)}
		</div>
	);
}
