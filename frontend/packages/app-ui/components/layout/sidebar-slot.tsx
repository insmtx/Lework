"use client";

import { createContext, type ReactNode, useContext, useMemo } from "react";

type SidebarSlotValue = { element: HTMLElement | null };

const SidebarSlotContext = createContext<SidebarSlotValue | undefined>(undefined);

/** 让页面把列表渲染进 Shell 的侧栏挂载点；没有 provider 时返回不可用。 */
export function SidebarSlotProvider({
	element,
	children,
}: {
	element: HTMLElement | null;
	children: ReactNode;
}) {
	const value = useMemo(() => ({ element }), [element]);
	return <SidebarSlotContext.Provider value={value}>{children}</SidebarSlotContext.Provider>;
}

export function useSidebarSlot(): { available: boolean; element: HTMLElement | null } {
	const value = useContext(SidebarSlotContext);
	return { available: value !== undefined, element: value?.element ?? null };
}
