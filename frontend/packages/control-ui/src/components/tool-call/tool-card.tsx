"use client";

import { formatTimingDuration } from "@lework/api";
import { toolView } from "@lework/tool-view";
import { cn } from "@lework/ui/lib/utils";
import { Loader2 } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import type { ContentPart } from "../../types";
import { LiveDuration } from "../live-duration";
import { RawJson } from "./raw-json";
import { SubagentDialog } from "./subagent-dialog";
import { ToolBlocks } from "./tool-blocks";

/**
 * ToolCard 把工具调用渲染成可折叠卡片。
 *
 * 通常展开后原地显示块内容；子代理改用弹层，因为它的 prompt 和结果都是长文，
 * 挤在会话流里会盖住上下文。
 */
export function ToolCard({
	part,
	defaultExpanded = false,
}: {
	part: ContentPart;
	/** 展示偏好为「展开」时，已完成的卡片也直接展开。 */
	defaultExpanded?: boolean;
}) {
	const view = useMemo(() => toolView(part), [part]);
	const running = view?.tone === "running";
	const timing = part.timing;
	// 只有运行中且带 started_at 才走实时增长；其余情况展示统一格式化的耗时。
	const startedAt =
		running && typeof timing?.started_at === "number" && timing.started_at > 0
			? timing.started_at
			: 0;
	// 运行中默认展开，跑完收起；用户自己点过就不再替他改变。
	const [expanded, setExpanded] = useState(running || defaultExpanded);
	const [dialogOpen, setDialogOpen] = useState(false);
	const userToggled = useRef(false);

	useEffect(() => {
		if (!running && !userToggled.current) setExpanded(defaultExpanded);
	}, [running, defaultExpanded]);

	if (!view) return null;

	const detail = view.subagent;
	const expandable = detail ? true : view.blocks.length > 0 || view.raw !== "";
	const toneClass =
		view.tone === "error"
			? "text-destructive"
			: view.tone === "ok"
				? "text-emerald-600 dark:text-emerald-400"
				: "text-muted-foreground";

	const toggle = () => {
		if (!expandable) return;
		userToggled.current = true;
		if (detail) {
			setDialogOpen(true);
			return;
		}
		setExpanded((value) => !value);
	};

	return (
		<>
			<div className="rounded-lg border bg-background/80 text-xs shadow-sm">
				<button
					type="button"
					onClick={toggle}
					disabled={!expandable}
					aria-label={detail ? "打开子任务详情" : "展开或收起工具调用详情"}
					aria-expanded={expandable ? expanded : undefined}
					className="flex w-full items-center gap-2 px-3 py-2 text-left disabled:cursor-default"
				>
					<span className="w-3 shrink-0 font-mono text-muted-foreground">
						{expandable ? (detail ? "›" : expanded ? "▾" : "▸") : "•"}
					</span>
					<span className="shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] uppercase tracking-wide text-muted-foreground">
						tool
					</span>
					<span className="truncate font-mono font-medium">{view.tool}</span>
					<span className={cn("ml-auto flex shrink-0 items-center gap-1 text-[11px]", toneClass)}>
						{running ? <Loader2 aria-label="运行中" className="size-3 animate-spin" /> : null}
						{view.status}
						{startedAt > 0 ? (
							<LiveDuration startedAt={startedAt} />
						) : timing ? (
							<span className="tabular-nums">{formatTimingDuration(timing)}</span>
						) : null}
					</span>
				</button>

				{(detail || !expanded) && view.summary !== "" ? (
					<div className="truncate px-3 pb-2 text-[11px] text-muted-foreground">{view.summary}</div>
				) : null}

				{!detail && expanded ? (
					<div className="space-y-2 border-t px-3 py-2">
						<ToolBlocks blocks={view.blocks} />
						<RawJson text={view.raw} />
					</div>
				) : null}
			</div>

			{detail ? (
				<SubagentDialog
					open={dialogOpen}
					detail={detail}
					blocks={view.blocks}
					raw={view.raw}
					onClose={() => setDialogOpen(false)}
				/>
			) : null}
		</>
	);
}

export function ToolCardList({
	parts,
	defaultExpanded = false,
}: {
	parts: ContentPart[];
	defaultExpanded?: boolean;
}) {
	const tools = parts.filter((part) => part.type === "tool");
	if (tools.length === 0) return null;

	return (
		<div className="mt-2 space-y-1.5">
			{tools.map((part, index) => (
				<ToolCard
					key={part.callID || `${part.tool || "tool"}-${index}`}
					part={part}
					defaultExpanded={defaultExpanded}
				/>
			))}
		</div>
	);
}
