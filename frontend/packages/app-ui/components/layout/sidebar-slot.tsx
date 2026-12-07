"use client";

import { createContext, type ReactNode, useContext, useMemo } from "react";

type SidebarSlotValue = {
	element: HTMLElement | null;
	collapsed: boolean;
	expand: () => void;
	toggle: () => void;
};

const SidebarSlotContext = createContext<SidebarSlotValue | undefined>(undefined);

/** 让页面把列表渲染进 Shell 的侧栏挂载点；没有 provider 时返回不可用。 */
export function SidebarSlotProvider({
	element,
	collapsed = false,
	expand,
	toggle,
	children,
}: {
	element: HTMLElement | null;
	collapsed?: boolean;
	expand?: () => void;
	toggle?: () => void;
	children: ReactNode;
}) {
	const value = useMemo(
		() => ({
			element,
			collapsed,
			expand: expand ?? (() => undefined),
			toggle: toggle ?? (() => undefined),
		}),
		[element, collapsed, expand, toggle],
	);
	return <SidebarSlotContext.Provider value={value}>{children}</SidebarSlotContext.Provider>;
}

export function useSidebarSlot(): {
	available: boolean;
	element: HTMLElement | null;
	collapsed: boolean;
	expand: () => void;
	toggle: () => void;
} {
	const value = useContext(SidebarSlotContext);
	return {
		available: value !== undefined,
		element: value?.element ?? null,
		collapsed: value?.collapsed ?? false,
		expand: value?.expand ?? (() => undefined),
		toggle: value?.toggle ?? (() => undefined),
	};
}
