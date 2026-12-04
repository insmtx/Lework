"use client";

import { Button } from "@lework/ui/components/ui/button";
import { Volume2 } from "lucide-react";

import { focusSpeechSource } from "../speech-focus";
import { useSpeechSourceVisible } from "../speech-visibility";
import { useActiveSpeech } from "../use-speech";

/**
 * SpeechIndicator 在离开原文视图时给出全局停止入口。
 *
 * 来源仍在屏上时返回 null：原文页本来就有朗读/停止按钮，重复出现只会挡住内容。
 */
export function SpeechIndicator({ onOpen }: { onOpen: (href: string) => void }) {
	const { source, stop } = useActiveSpeech();
	const sourceVisible = useSpeechSourceVisible();
	if (!source || sourceVisible) return null;

	return (
		<div
			role="status"
			className="pointer-events-none fixed inset-x-0 bottom-[max(1rem,env(safe-area-inset-bottom))] z-50 flex justify-center px-4"
		>
			<div className="pointer-events-auto flex max-w-full items-center gap-1 rounded-full border bg-background/95 py-1 pl-3 pr-1 text-sm shadow-lg backdrop-blur">
				<button
					type="button"
					className="flex min-w-0 items-center gap-1.5 rounded-full py-1 text-left"
					onClick={() => {
						focusSpeechSource();
						onOpen(source.href);
					}}
				>
					<Volume2 className="size-4 shrink-0" />
					<span className="truncate">正在朗读 · {source.label}</span>
				</button>
				<Button variant="ghost" size="sm" onClick={stop}>
					停止
				</Button>
			</div>
		</div>
	);
}
