"use client";

import { Button } from "@lework/ui/components/ui/button";
import { WifiOff } from "lucide-react";

function formatTime(timestamp: number): string {
	return new Date(timestamp).toLocaleTimeString("zh-CN", {
		hour: "2-digit",
		minute: "2-digit",
		hour12: false,
	});
}

/** OfflineBanner 是离线控制台顶部的只读提示，重试走整页 reload。 */
export function OfflineBanner({ lastSyncedAt }: { lastSyncedAt: number | null }) {
	return (
		<div
			role="status"
			className="flex items-center justify-between gap-3 border-b border-[var(--lework-warning-border)] bg-[var(--lework-warning-soft)] px-4 py-2 text-xs text-[var(--lework-warning)]"
		>
			<span className="flex min-w-0 items-center gap-1.5">
				<WifiOff className="size-3.5 shrink-0" />
				<span className="truncate">
					离线{lastSyncedAt ? ` · 数据截止 ${formatTime(lastSyncedAt)}` : ""}
				</span>
			</span>
			<Button variant="ghost" size="sm" onClick={() => window.location.reload()}>
				重试
			</Button>
		</div>
	);
}
