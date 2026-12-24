"use client";

import {
	LEFT_RAIL_DEFAULT_WIDTH,
	LEFT_RAIL_MAX_WIDTH,
	LEFT_RAIL_MIN_WIDTH,
	useLayoutStore,
} from "@lework/store";
import { Button } from "@lework/ui/components/ui/button";
import {
	CalendarClock,
	ChartColumn,
	ChevronDown,
	ChevronRight,
	FolderGit2,
	MessageSquare,
	Network,
	RefreshCcw,
	Server,
	Settings,
	ShieldCheck,
	X,
} from "lucide-react";
import type { ReactNode, PointerEvent as ReactPointerEvent } from "react";
import { useEffect, useRef, useState } from "react";
import { APP_LOGO_SRC } from "../../assets";
import { ProtectedImage } from "../avatar/ProtectedImage";
import { useBrandIdentity } from "../private-deployment/useBrandIdentity";
import { type AppRoute, isRouteActive } from "./route-active";

const LEFT_RAIL_COLLAPSED_WIDTH = 0;

export type { AppRoute } from "./route-active";

export type AppNavigation = {
	currentPath: string;
	goToRoute: (route: AppRoute) => void;
	goToPath?: (path: string) => void;
	/** 只改地址不改历史；控制台内切换会话用它。 */
	replacePath?: (path: string) => void;
};

type NavItem = { route: Exclude<AppRoute, "settings">; label: string; icon: ReactNode };

const primaryNav: NavItem[] = [
	{ route: "chat", label: "新任务", icon: <MessageSquare className="size-5" /> },
	{ route: "workspaces", label: "项目", icon: <FolderGit2 className="size-5" /> },
	{ route: "usage", label: "使用量", icon: <ChartColumn className="size-5" /> },
];

const secondaryNav: NavItem[] = [
	{ route: "schedules", label: "定时任务", icon: <CalendarClock className="size-5" /> },
	{ route: "nodes", label: "我的电脑", icon: <Server className="size-5" /> },
	{ route: "pending", label: "待处理", icon: <ShieldCheck className="size-5" /> },
];

type PublicEnv = {
	readonly VITE_LEWORK_APP_VERSION?: string;
};

const appVersion = getAppVersion();
const brandVersionLabel = appVersion.startsWith("v") ? appVersion : `v${appVersion}`;

export function LeftRail({
	logoSrc = APP_LOGO_SRC,
	navigation,
	account,
	slotRef,
}: {
	logoSrc?: string;
	navigation?: AppNavigation;
	account?: ReactNode;
	/** 页面把自己的列表挂到这里，侧栏因此仍是一根而不是两栏拼接。 */
	slotRef?: (element: HTMLDivElement | null) => void;
}) {
	const { logo: customBrandLogo, name: brandName } = useBrandIdentity();
	const { leftRailCollapsed, leftRailWidth, setLeftRailWidth } = useLayoutStore((s) => s);
	const secondaryActive = secondaryNav.some((item) =>
		isRouteActive(navigation?.currentPath, item.route),
	);
	const [secondaryOpen, setSecondaryOpen] = useState(false);

	useEffect(() => {
		if (secondaryActive) setSecondaryOpen(true);
	}, [secondaryActive]);

	/* ── Desktop update notifier ── */
	const [promptOpen, setPromptOpen] = useState(false);
	const [desktopUpdateState, setDesktopUpdateState] = useState<DesktopUpdateState | null>(null);
	const [installing, setInstalling] = useState(false);
	const [installError, setInstallError] = useState<string | null>(null);
	const previousPhaseRef = useRef<DesktopUpdateState["phase"] | null>(null);
	const previousVersionRef = useRef<string | undefined>(undefined);
	const snoozeTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
	const updatePromptSnoozeMs = 5 * 60 * 1000;
	const updatePromptRefreshMs = 2 * 60 * 1000;
	const versionUpdateImageSrc = new URL(
		"../../../../apps/desktop/resources/octopus_version_update.png",
		import.meta.url,
	).href;
	const promptVersion =
		desktopUpdateState?.downloadedVersion ?? desktopUpdateState?.availableVersion;

	const clearSnoozeTimer = () => {
		if (snoozeTimerRef.current) {
			clearTimeout(snoozeTimerRef.current);
			snoozeTimerRef.current = null;
		}
	};

	const openUpdatePrompt = () => {
		clearSnoozeTimer();
		setInstallError(null);
		setPromptOpen(true);
	};

	const snoozeUpdatePrompt = () => {
		setPromptOpen(false);
		if (!promptVersion || installing) return;
		clearSnoozeTimer();
		snoozeTimerRef.current = setTimeout(() => {
			setPromptOpen(true);
			snoozeTimerRef.current = null;
		}, updatePromptSnoozeMs);
	};

	useEffect(() => {
		const api = getDesktopUpdateApi();
		if (!api) return;

		let mounted = true;

		void api.getState().then((state) => {
			if (!mounted) return;
			setDesktopUpdateState(state);
			previousPhaseRef.current = state.phase;
			previousVersionRef.current = state.availableVersion ?? state.downloadedVersion;
			if (state.phase === "downloaded") {
				openUpdatePrompt();
			}
		});

		const unsubscribe = api.subscribe((state) => {
			setDesktopUpdateState(state);
			const previousPhase = previousPhaseRef.current;
			const previousVersion = previousVersionRef.current;
			const nextVersion = state.availableVersion ?? state.downloadedVersion;

			if (
				state.phase === "downloaded" &&
				(previousPhase !== "downloaded" || previousVersion !== nextVersion)
			) {
				openUpdatePrompt();
			}

			previousPhaseRef.current = state.phase;
			previousVersionRef.current = nextVersion;
		});

		return () => {
			mounted = false;
			clearSnoozeTimer();
			unsubscribe();
		};
	}, []);

	useEffect(() => {
		if (!promptOpen) return;

		const api = getDesktopUpdateApi();
		if (!api) return;

		let cancelled = false;

		const refreshPromptUpdateState = async () => {
			const state = await api.getState().catch(() => null);
			if (!state || cancelled) return;
			setDesktopUpdateState(state);

			if (!state.canCheck || state.phase === "checking" || state.phase === "downloading") {
				return;
			}

			const nextState = await api.checkForUpdates().catch(() => null);
			if (!nextState || cancelled) return;
			setDesktopUpdateState(nextState);
		};

		void refreshPromptUpdateState();
		const intervalId = setInterval(refreshPromptUpdateState, updatePromptRefreshMs);

		return () => {
			cancelled = true;
			clearInterval(intervalId);
		};
	}, [promptOpen]);

	const handleInstallNow = async () => {
		setInstalling(true);
		setInstallError(null);
		try {
			const desktopUpdateApi = getDesktopUpdateApi();
			if (!desktopUpdateApi) {
				setInstalling(false);
				setInstallError("当前环境暂不支持自动安装更新");
				return;
			}

			const accepted = await desktopUpdateApi.quitAndInstall();
			if (!accepted) {
				setInstalling(false);
				setInstallError("当前还没有可安装的更新");
			}
		} catch (error) {
			setInstalling(false);
			setInstallError(error instanceof Error ? error.message : "启动安装失败，请稍后重试");
		}
	};
	/* ── end Desktop update notifier ── */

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
			aria-hidden={leftRailCollapsed}
			inert={leftRailCollapsed}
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
								className="lework-nav-item"
							>
								<span className="lework-nav-icon">{item.icon}</span>
								<span className="flex-1 truncate font-medium">{item.label}</span>
							</button>
						))}
					</div>
					<div className="mt-2 space-y-1 pt-1">
						{secondaryOpen ? (
							<div id="left-rail-secondary-nav" className="space-y-1">
								{secondaryNav.map((item) => (
									<button
										key={item.route}
										type="button"
										onClick={() => navigation?.goToRoute(item.route)}
										data-active={isRouteActive(navigation?.currentPath, item.route)}
										aria-current={
											isRouteActive(navigation?.currentPath, item.route) ? "page" : undefined
										}
										className="lework-nav-item"
									>
										<span className="lework-nav-icon">{item.icon}</span>
										<span className="flex-1 truncate font-medium">{item.label}</span>
									</button>
								))}
							</div>
						) : null}
						<button
							type="button"
							onClick={() => setSecondaryOpen((open) => !open)}
							aria-expanded={secondaryOpen}
							aria-controls="left-rail-secondary-nav"
							className="group flex w-full items-center gap-2 py-1 text-xs text-[var(--lework-text-subtle)] transition-colors hover:text-[var(--lework-text-strong)]"
						>
							<span aria-hidden="true" className="h-px flex-1 bg-[var(--lework-sidebar-border)]" />
							<span className="flex items-center gap-1 rounded-full px-2 py-0.5 font-medium transition-colors group-hover:bg-[color-mix(in_srgb,var(--lework-text)_8%,transparent)]">
								{secondaryOpen ? "收起" : "展开"}
								{secondaryOpen ? (
									<ChevronDown aria-hidden="true" className="size-3.5" />
								) : (
									<ChevronRight aria-hidden="true" className="size-3.5" />
								)}
							</span>
							<span aria-hidden="true" className="h-px flex-1 bg-[var(--lework-sidebar-border)]" />
						</button>
					</div>
				</nav>
				<div ref={slotRef} className="flex min-h-0 flex-1 flex-col overflow-hidden" />
			</div>

			<div className="lework-sidebar-footer shrink-0 space-y-1">
				<button
					type="button"
					onClick={() => navigation?.goToRoute("settings")}
					data-active={isRouteActive(navigation?.currentPath, "settings")}
					aria-current={isRouteActive(navigation?.currentPath, "settings") ? "page" : undefined}
					className="lework-nav-item"
				>
					<span className="lework-nav-icon">
						<Settings className="size-5" />
					</span>
					<span className="flex-1 truncate font-medium">设置</span>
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
				onDoubleClick={() => setLeftRailWidth(LEFT_RAIL_DEFAULT_WIDTH)}
				onKeyDown={(event) => {
					if (event.key === "ArrowLeft") setLeftRailWidth(leftRailWidth - 8);
					if (event.key === "ArrowRight") setLeftRailWidth(leftRailWidth + 8);
				}}
			/>

			{promptOpen ? (
				<div className="absolute inset-x-2 bottom-2 z-50 overflow-hidden rounded-2xl border border-[#4F46E5]/20 bg-[#EEEDFF]/95 text-slate-950 shadow-[0_12px_30px_rgba(79,70,229,0.2)] backdrop-blur">
					<div className="flex">
						<img
							src={versionUpdateImageSrc}
							alt=""
							className="h-[68px] w-[68px] shrink-0 self-end object-contain object-bottom-left"
							aria-hidden="true"
						/>
						<div className="min-w-0 flex-1 px-2.5 py-2">
							<Button
								type="button"
								variant="ghost"
								size="icon-xs"
								className="absolute top-1.5 right-2.5 rounded-full text-slate-950/65 hover:bg-white/50 hover:text-slate-950"
								onClick={snoozeUpdatePrompt}
								disabled={installing}
								aria-label="稍后安装"
							>
								<X className="size-3.5" />
							</Button>
							<div className="pr-7">
								<div className="truncate text-[14px] font-semibold leading-5">新版本已就绪</div>
								<div className="truncate text-[13px] leading-4 text-slate-900/60">
									{promptVersion ? `V${promptVersion.replace(/^v/i, "")}` : "V"}
								</div>
							</div>
							<div className="mt-1 flex items-center justify-end">
								<Button
									type="button"
									size="sm"
									className="h-7 min-w-20 rounded-lg bg-slate-950 px-3.5 text-sm text-white hover:bg-slate-800"
									onClick={handleInstallNow}
									disabled={installing}
								>
									<RefreshCcw className={installing ? "size-3.5 animate-spin" : "size-3.5"} />
									{installing ? "更新中" : "更新"}
								</Button>
							</div>
							{installError ? (
								<div className="mt-2 truncate text-xs text-red-500">{installError}</div>
							) : null}
						</div>
					</div>
				</div>
			) : null}
		</aside>
	);
}

/** 桌面构建注入 VITE_ 版本，Web 由 next.config 注入 NEXT_PUBLIC_ 版本。 */
export function getAppVersion(): string {
	const viteVersion = (import.meta as ImportMeta & { readonly env?: PublicEnv }).env
		?.VITE_LEWORK_APP_VERSION;
	const nextVersion =
		typeof process !== "undefined" ? process.env.NEXT_PUBLIC_LEWORK_APP_VERSION : undefined;
	return viteVersion?.trim() || nextVersion?.trim() || "0.0.0";
}

type DesktopUpdatePhase =
	| "idle"
	| "checking"
	| "available"
	| "downloading"
	| "downloaded"
	| "up-to-date"
	| "error"
	| "unsupported";

type DesktopUpdateState = {
	currentVersion: string;
	phase: DesktopUpdatePhase;
	message: string;
	availableVersion?: string;
	downloadedVersion?: string;
	downloadUrl?: string;
	progressPercent?: number;
	releaseNotes?: string;
	canCheck: boolean;
	canRestart: boolean;
};

type DesktopUpdateApi = {
	getState: () => Promise<DesktopUpdateState>;
	checkForUpdates: () => Promise<DesktopUpdateState>;
	quitAndInstall: () => Promise<boolean>;
	openExternal: (url: string) => Promise<boolean>;
	subscribe: (listener: (state: DesktopUpdateState) => void) => () => void;
};

function getDesktopUpdateApi(): DesktopUpdateApi | null {
	if (typeof window === "undefined") {
		return null;
	}

	return ((window as Window & { leworkDesktop?: DesktopUpdateApi }).leworkDesktop ??
		null) as DesktopUpdateApi | null;
}
