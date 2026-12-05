"use client";

import { useLayoutStore } from "@lework/store";
import { PanelLeftOpen } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { type AppNavigation, LeftRail } from "./LeftRail";
import { SidebarSlotProvider } from "./sidebar-slot";

export function Shell({
	logoSrc,
	navigation,
	account,
	banner,
	children,
}: {
	logoSrc?: string;
	navigation?: AppNavigation;
	account?: ReactNode;
	banner?: ReactNode;
	children?: ReactNode;
}) {
	const [isClientMounted, setIsClientMounted] = useState(false);
	const [sidebarSlotElement, setSidebarSlotElement] = useState<HTMLElement | null>(null);
	const leftRailCollapsed = useLayoutStore((s) => s.leftRailCollapsed);
	const setLeftRailCollapsed = useLayoutStore((s) => s.setLeftRailCollapsed);

	useEffect(() => {
		// 中文注释：客户端挂载后再渲染工作台，确保侧边栏本地偏好不会参与 SSR hydration。
		setIsClientMounted(true);
	}, []);

	useEffect(() => {
		const onKeyDown = (event: KeyboardEvent) => {
			if (!(event.metaKey || event.ctrlKey) || event.altKey) return;
			if (event.key.toLowerCase() !== "b") return;
			event.preventDefault();
			setLeftRailCollapsed(!leftRailCollapsed);
		};
		window.addEventListener("keydown", onKeyDown);
		return () => window.removeEventListener("keydown", onKeyDown);
	}, [leftRailCollapsed, setLeftRailCollapsed]);

	if (!isClientMounted) {
		return <div className="lework-app-shell" aria-hidden="true" />;
	}

	return (
		<SidebarSlotProvider element={sidebarSlotElement}>
			<div className="lework-app-shell">
				<LeftRail
					logoSrc={logoSrc}
					navigation={navigation}
					account={account}
					slotRef={setSidebarSlotElement}
				/>
				<div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
					{banner}
					{children}
				</div>
				{leftRailCollapsed ? (
					<button
						type="button"
						onClick={() => setLeftRailCollapsed(false)}
						aria-label="展开侧栏"
						title="展开侧栏 (Ctrl+B)"
						className="fixed bottom-4 left-4 z-50 inline-flex size-9 items-center justify-center rounded-full border border-[var(--lework-sidebar-border)] bg-[var(--lework-sidebar-bg)] text-[var(--lework-text)] shadow-md hover:bg-[var(--lework-primary-softer)]"
					>
						<PanelLeftOpen className="size-4" />
					</button>
				) : null}
			</div>
		</SidebarSlotProvider>
	);
}
