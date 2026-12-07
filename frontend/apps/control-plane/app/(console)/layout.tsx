"use client";

import {
	ConsoleShell,
	consoleRoutes,
	createConsoleNavigation,
	SpeechIndicator,
	ThemeProvider,
} from "@lework/control-ui";
import { usePathname, useRouter } from "next/navigation";
import type { ReactNode } from "react";

/**
 * 内嵌 UI 与 apps/web 共用同一套外壳与五入口；壳在这里持有 API 客户端与鉴权，
 * 页面自身不再包 ControlApiProvider / ControlAuthGate。
 */
export default function ConsoleLayout({ children }: { children: ReactNode }) {
	const pathname = usePathname();
	const router = useRouter();
	return (
		<ThemeProvider>
			<ConsoleShell
				navigation={createConsoleNavigation({
					pathname,
					push: (path) => router.push(path),
					replace: (path) => router.replace(path),
				})}
				onOpenProject={(key) =>
					router.push(`${consoleRoutes.workspaces}?project=${encodeURIComponent(key)}`)
				}
			>
				{children}
			</ConsoleShell>
			<SpeechIndicator onOpen={(href) => router.push(href)} />
		</ThemeProvider>
	);
}
