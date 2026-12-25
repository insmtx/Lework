"use client";

import { reasoningText, summarizeTimings, visibleReasoning } from "@lework/api";
import { useState } from "react";
import type { Message } from "../types";
import { LiveDuration } from "./live-duration";

/**
 * ReasoningCard 展示助手消息里的思考片段。
 *
 * brief 先压成一段摘要、点开看全文；full 直接展开。思考属于执行过程，
 * 和正文分开，避免长推理把答案挤出屏幕。
 */
export function ReasoningCard({ message, mode }: { message: Message; mode: "brief" | "full" }) {
	const [expanded, setExpanded] = useState(mode === "full");
	const text = reasoningText(message);
	const preview = visibleReasoning(message, "brief");
	const timing = summarizeTimings(
		(message.parts ?? []).flatMap((part) =>
			part.type === "reasoning" && part.timing ? [part.timing] : [],
		),
	);

	if (!text) return null;

	return (
		<div className="mt-2 rounded-lg border bg-muted/40 text-xs">
			<button
				type="button"
				onClick={() => setExpanded((open) => !open)}
				aria-label="展开或收起思考过程"
				className="flex w-full items-center gap-1.5 px-3 py-1.5 text-left font-medium text-muted-foreground hover:text-foreground"
			>
				<span aria-hidden className="w-3 font-mono">
					{expanded ? "▾" : "▸"}
				</span>
				思考过程
				{timing.startedAt !== undefined || timing.label ? (
					<span className="ml-auto shrink-0 text-[11px] tabular-nums">
						{timing.startedAt !== undefined ? (
							<LiveDuration startedAt={timing.startedAt} />
						) : (
							timing.label
						)}
					</span>
				) : null}
			</button>
			<p className="whitespace-pre-wrap px-3 pb-2 leading-relaxed text-muted-foreground">
				{expanded ? text : preview}
			</p>
		</div>
	);
}
