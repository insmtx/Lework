"use client";

import { Button } from "@lework/ui/components/ui/button";
import { cn } from "@lework/ui/lib/utils";
import { ChevronLeft } from "lucide-react";
import type { ReactNode } from "react";
import { SidebarToggleButton } from "./sidebar-toggle-button";

export interface PageHeaderProps {
	icon?: ReactNode;
	title: ReactNode;
	description?: ReactNode;
	meta?: ReactNode;
	actions?: ReactNode;
	onBack?: () => void;
	/** 返回按钮的可访问名称；由页面说明返回到哪里。 */
	backLabel?: string;
	className?: string;
}

/**
 * PageHeader 是内容区统一的标题带：图标/返回、标题、说明、meta 与右侧操作。
 *
 * 只负责结构，不接管页面状态；各页仍自己决定按钮和导航行为。
 */
export function PageHeader({
	icon,
	title,
	description,
	meta,
	actions,
	onBack,
	backLabel = "返回",
	className,
}: PageHeaderProps) {
	return (
		<header className={cn("lework-page-header", className)}>
			<div className="lework-page-header-main">
				<SidebarToggleButton className="-ml-1 shrink-0" />
				{onBack ? (
					<Button
						variant="ghost"
						size="icon-sm"
						className="-ml-1 shrink-0"
						onClick={onBack}
						aria-label={backLabel}
					>
						<ChevronLeft className="size-4" />
					</Button>
				) : null}
				{icon ? <span className="lework-icon-tile">{icon}</span> : null}
				<div className="min-w-0">
					<h1 className="lework-page-title">{title}</h1>
					{description ? <p className="lework-page-description">{description}</p> : null}
					{meta ? <div className="lework-page-meta">{meta}</div> : null}
				</div>
			</div>
			{actions ? <div className="lework-page-actions">{actions}</div> : null}
		</header>
	);
}
