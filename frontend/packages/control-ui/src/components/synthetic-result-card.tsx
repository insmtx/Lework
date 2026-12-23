"use client";

import {
	backgroundResultKindLabel,
	backgroundResultStateLabel,
	type SyntheticBackgroundResult,
} from "@lework/api";
import { MarkdownRenderer } from "@lework/app-ui/components/common/MarkdownRenderer";
import { cn } from "@lework/ui/lib/utils";

/**
 * SyntheticResultCard 把 <background-result> 合成事件渲染成可读卡片。
 *
 * shell / codemode 的输出按原样保留在等宽区域，不能交给 Markdown 吞掉
 * 缩进和下划线；子代理、图片与视频正文是 Markdown，继续走统一渲染器。
 */
export function SyntheticResultCard({
	result,
	directory,
	onOpenFile,
}: {
	result: SyntheticBackgroundResult;
	directory?: string;
	onOpenFile?: (path: string) => void;
}) {
	const rawOutput = result.kind === "shell" || result.kind === "codemode";
	const summary = result.command ?? result.description ?? result.id ?? "";
	const toneClass =
		result.state === "error"
			? "text-destructive"
			: result.state === "completed"
				? "text-emerald-600 dark:text-emerald-400"
				: "text-muted-foreground";

	return (
		<div className="rounded-lg border bg-background/80 text-xs shadow-sm">
			<div className="flex items-center gap-2 px-3 py-2">
				<span className="shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] uppercase tracking-wide text-muted-foreground">
					{backgroundResultKindLabel(result.kind)}
				</span>
				{summary ? (
					<span className="min-w-0 flex-1 truncate font-mono text-muted-foreground">{summary}</span>
				) : (
					<span className="min-w-0 flex-1" />
				)}
				<span className={cn("shrink-0 text-[11px]", toneClass)}>
					{backgroundResultStateLabel(result.state)}
				</span>
			</div>
			{result.body ? (
				rawOutput ? (
					<pre className="max-h-96 overflow-auto whitespace-pre-wrap break-words border-t bg-muted/30 px-3 py-2 font-mono text-[11px] leading-relaxed">
						{result.body}
					</pre>
				) : (
					<div className="border-t px-3 py-2">
						<MarkdownRenderer
							content={result.body}
							className="markdown-body"
							fileLinks={directory && onOpenFile ? { directory, onOpen: onOpenFile } : undefined}
						/>
					</div>
				)
			) : null}
		</div>
	);
}
