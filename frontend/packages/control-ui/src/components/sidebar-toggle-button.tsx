"use client";

import { useSidebarSlot } from "@lework/app-ui/sidebar-slot";
import { Button } from "@lework/ui/components/ui/button";
import { PanelLeftClose, PanelLeftOpen } from "lucide-react";

/**
 * 侧栏收起/展开的唯一入口。
 *
 * 固定放在内容标题栏最左，两种状态都在同一位置，避免按钮在屏幕两端跳；
 * 键盘用户另有 Ctrl/Cmd+B。
 */
export function SidebarToggleButton({ className }: { className?: string }) {
	const { available, collapsed, toggle } = useSidebarSlot();

	if (!available) return null;

	return (
		<Button
			variant="ghost"
			size="icon-sm"
			className={className}
			onClick={toggle}
			aria-label={collapsed ? "展开侧栏" : "收起侧栏"}
			title={collapsed ? "展开侧栏 (Ctrl+B)" : "收起侧栏 (Ctrl+B)"}
		>
			{collapsed ? <PanelLeftOpen className="size-4" /> : <PanelLeftClose className="size-4" />}
		</Button>
	);
}
