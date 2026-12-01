"use client";

import { LEFT_RAIL_MAX_WIDTH, LEFT_RAIL_MIN_WIDTH, useLayoutStore } from "@lework/store";
import { cn } from "@lework/ui/lib/utils";
import {
	ChevronsLeft,
	ChevronsRight,
	FolderGit2,
	MessageSquare,
	Network,
	Server,
	Settings,
	ShieldCheck,
} from "lucide-react";
import type { ReactNode, PointerEvent as ReactPointerEvent } from "react";
import { APP_LOGO_SRC } from "../../assets";
import { ProtectedImage } from "../avatar/ProtectedImage";
import { useBrandIdentity } from "../private-deployment/useBrandIdentity";
import { type AppRoute, isRouteActive } from "./route-active";

const LEFT_RAIL_COLLAPSED_WIDTH = 50;

export type { AppRoute } from "./route-active";

export type AppNavigation = {
	currentPath: string;
	goToRoute: (route: AppRoute) => void;
	goToPath?: (path: string) => void;
};

const primaryNav: Array<{ route: Exclude<AppRoute, "settings">; label: string; icon: ReactNode }> =
	[
		{ route: "chat", label: "新任务", icon: <MessageSquare className="size-5" /> },
		{ route: "workspaces", label: "项目", icon: <FolderGit2 className="size-5" /> },
		{ route: "nodes", label: "我的电脑", icon: <Server className="size-5" /> },
		{ route: "pending", label: "待处理", icon: <ShieldCheck className="size-5" /> },
	];

const appVersion = getAppVersion();
const brandVersionLabel = appVersion.startsWith("v") ? appVersion : `v${appVersion}`;

export function LeftRail({
	logoSrc = APP_LOGO_SRC,
	navigation,
	account,
}: {
	logoSrc?: string;
	navigation?: AppNavigation;
	account?: ReactNode;
}) {
	const { logo: customBrandLogo, name: brandName } = useBrandIdentity();
	const { leftRailCollapsed, leftRailWidth, setLeftRailCollapsed, setLeftRailWidth } =
		useLayoutStore((s) => s);


	const handleResizePointerDown = (event: ReactPointerEvent<HTMLHRElement>) => {
		if (leftRailCollapsed) return;

		const startX = event.clientX;
		const startWidth = leftRailWidth;
		const pointerId = event.pointerId;
		const target = event.currentTarget;

		target.setPointerCapture(pointerId);

		const handlePointerMove = (moveEvent: PointerEvent) => {
			setLeftRailWidth(startWidth + (moveEvent.clientX - startX));
		};

		const handlePointerUp = () => {
			if (target.hasPointerCapture(pointerId)) {
				target.releasePointerCapture(pointerId);
			}
			target.removeEventListener("pointermove", handlePointerMove);
			target.removeEventListener("pointerup", handlePointerUp);
			target.removeEventListener("pointercancel", handlePointerUp);
		};

		target.addEventListener("pointermove", handlePointerMove);
		target.addEventListener("pointerup", handlePointerUp);
		target.addEventListener("pointercancel", handlePointerUp);
	};

	const sidebarWidth = leftRailCollapsed ? LEFT_RAIL_COLLAPSED_WIDTH : leftRailWidth;

	return (
		<aside
			className="lework-sidebar relative"
			data-collapsed={leftRailCollapsed}
			style={{ width: `${sidebarWidth}px` }}
		>
			<div className="lework-brand">
				<div className="lework-brand-main">
					<div className="lework-logo-placeholder" aria-hidden="true">
						{customBrandLogo ? (
							<ProtectedImage
								src={customBrandLogo}
								alt=""
								className="lework-logo-image"
								fallback={
									<img
										src={logoSrc}
										alt=""
										className="lework-logo-image"
										onError={(event) => {
											event.currentTarget.hidden = true;
										}}
									/>
								}
							/>
						) : (
							<img
								src={logoSrc}
								alt=""
								className="lework-logo-image"
								onError={(event) => {
									event.currentTarget.hidden = true;
								}}
							/>
						)}
						<Network className="size-5" />
					</div>
					<div className="lework-sidebar-expandable min-w-0">
						<div className="lework-brand-title" title={brandName}>
							{brandName}
						</div>
						<div className="lework-brand-version">{brandVersionLabel}</div>
					</div>
				</div>
				<div className="lework-brand-actions flex shrink-0 items-center gap-0.5">
					<button
						type="button"
						className="lework-sidebar-toggle"
						aria-label={leftRailCollapsed ? "展开侧边栏" : "收起侧边栏"}
						onClick={() => setLeftRailCollapsed(!leftRailCollapsed)}
					>
						{leftRailCollapsed ? (
							<ChevronsRight className="size-[18px]" />
						) : (
							<ChevronsLeft className="size-[18px]" />
						)}
					</button>
				</div>
			</div>

			<div className="flex min-h-0 flex-1 flex-col overflow-hidden">
				<nav className="lework-nav shrink-0" aria-label="主导航">
					<div className="space-y-1">
						{primaryNav.map((item) => (
							<button
								key={item.route}
								type="button"
								onClick={() => navigation?.goToRoute(item.route)}
								data-active={isRouteActive(navigation?.currentPath, item.route)}
								aria-current={
									isRouteActive(navigation?.currentPath, item.route) ? "page" : undefined
								}
								className={cn("lework-nav-item", leftRailCollapsed && "justify-center")}
								title={leftRailCollapsed ? item.label : undefined}
							>
								<span className="lework-nav-icon">{item.icon}</span>
								<span className={cn("flex-1 truncate font-medium", leftRailCollapsed && "hidden")}>
									{item.label}
								</span>
							</button>
						))}
					</div>
				</nav>
			</div>

			<div className="lework-sidebar-footer shrink-0 space-y-1">
				<button
					type="button"
					onClick={() => navigation?.goToRoute("settings")}
					data-active={isRouteActive(navigation?.currentPath, "settings")}
					aria-current={isRouteActive(navigation?.currentPath, "settings") ? "page" : undefined}
					className={cn("lework-nav-item", leftRailCollapsed && "justify-center")}
					title={leftRailCollapsed ? "设置" : undefined}
				>
					<span className="lework-nav-icon">
						<Settings className="size-5" />
					</span>
					<span className={cn("flex-1 truncate font-medium", leftRailCollapsed && "hidden")}>
						设置
					</span>
				</button>
				{account ? <div className="min-w-0">{account}</div> : null}
			</div>

			<hr
				className="lework-sidebar-resize-handle"
				tabIndex={0}
				aria-orientation="vertical"
				aria-label="调整侧边栏宽度"
				aria-valuemin={LEFT_RAIL_MIN_WIDTH}
				aria-valuemax={LEFT_RAIL_MAX_WIDTH}
				aria-valuenow={leftRailWidth}
				onPointerDown={handleResizePointerDown}
				onKeyDown={(event) => {
					if (event.key === "ArrowLeft") setLeftRailWidth(leftRailWidth - 8);
					if (event.key === "ArrowRight") setLeftRailWidth(leftRailWidth + 8);
				}}
			/>
		</aside>
	);
}

/** 控制面由 next.config 注入 NEXT_PUBLIC_ 版本。 */
export function getAppVersion(): string {
	const nextVersion =
		typeof process !== "undefined" ? process.env.NEXT_PUBLIC_LEWORK_APP_VERSION : undefined;
	return nextVersion?.trim() || "0.0.0";
}

