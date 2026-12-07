"use client";

import type { AppNavigation } from "@lework/app-ui";
import { ConsoleShell, createConsoleNavigation, workspacePath } from "@lework/control-ui";
import { usePathname, useRouter } from "next/navigation";
import type { ReactNode } from "react";

// PTY 走 WebSocket，Next rewrite 不保证代理 Upgrade；跨机/反代部署时设置
// NEXT_PUBLIC_LEWORK_CONTROL_PLANE_WS_URL（如 wss://control.example.com）。
const wsBaseUrl = process.env.NEXT_PUBLIC_LEWORK_CONTROL_PLANE_WS_URL?.replace(/\/$/, "");

const ptyUrl = wsBaseUrl
	? ({ nodeID, sessionID, ptyID }: { nodeID: string; sessionID: string; ptyID: string }) =>
			`${wsBaseUrl}/api/pty/${encodeURIComponent(nodeID)}/${encodeURIComponent(sessionID)}/${encodeURIComponent(ptyID)}/ws`
	: undefined;

export function LeworkShell({ children }: { children: ReactNode }) {
	const router = useRouter();
	return (
		<ConsoleShell
			navigation={useWebNavigation()}
			ptyUrl={ptyUrl}
			onOpenProject={(key) => router.push(workspacePath(key))}
		>
			{children}
		</ConsoleShell>
	);
}

export function useWebNavigation(): AppNavigation {
	const pathname = usePathname();
	const router = useRouter();

	return createConsoleNavigation({
		pathname,
		push: (path) => router.push(path),
		replace: (path) => router.replace(path),
	});
}
