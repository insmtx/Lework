"use client";

import { useSidebarSlot } from "@lework/app-ui/sidebar-slot";
import { Button } from "@lework/ui/components/ui/button";
import { PanelLeftOpen } from "lucide-react";

/**
 * 收起侧栏后的唯一可见入口。放在各页标题栏里，而不是浮在内容上，
 * 避免盖住输入框等固定控件；键盘用户另有 Ctrl/Cmd+B。
 */
export function SidebarReopenButton({ className }: { className?: string }) {
	const { available, collapsed, expand } = useSidebarSlot();

	if (!available || !collapsed) return null;

	return (
		<Button
			variant="ghost"
			size="icon-sm"
			className={className}
			onClick={expand}
			aria-label="展开侧栏"
			title="展开侧栏 (Ctrl+B)"
		>
			<PanelLeftOpen className="size-4" />
		</Button>
	);
}
