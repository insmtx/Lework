"use client";

import { clearServerBaseURL } from "@lework/store";
import { Button } from "@lework/ui/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@lework/ui/components/ui/dialog";
import { Loader2, Monitor, Power, Server } from "lucide-react";
import { useEffect, useState } from "react";
import { useControlApi } from "../context";

type DesktopMode = "local" | "remote";

type DesktopModeState = {
	mode: DesktopMode | "unconfigured";
	localAvailable: boolean;
	platform: string;
};

type LocalNodePhase = "idle" | "starting" | "running" | "stopped";

type LocalNodeState = {
	phase: LocalNodePhase;
	nodeID?: string;
	server?: string;
};

type DesktopModeBridge = {
	getMode?: () => Promise<DesktopModeState>;
	setMode?: (mode: DesktopMode) => Promise<void>;
	getLocalNodeState?: () => Promise<LocalNodeState>;
	joinLocalNode?: (code: string) => Promise<LocalNodeState>;
	stopLocalNode?: () => Promise<{ nodeID?: string }>;
	clearLocalNode?: () => Promise<void>;
};

function getDesktopBridge(): DesktopModeBridge | null {
	if (typeof window === "undefined") return null;
	return (window as Window & { leworkDesktop?: DesktopModeBridge }).leworkDesktop ?? null;
}

/** 登出或切换服务器前清掉本机节点身份；旧控制面的节点记录保留为离线。 */
export async function clearDesktopLocalNodeIdentity(): Promise<void> {
	const bridge = getDesktopBridge();
	try {
		await bridge?.clearLocalNode?.();
	} catch {
		// 清理失败不阻塞登出；下次切服务器 / 启动时会再次清理。
	}
}

function modeLabel(mode: DesktopMode): string {
	return mode === "local" ? "单机模式" : "连接服务器模式";
}

function unsupportedLocalReason(platform: string): string {
	return platform === "darwin"
		? "macOS 暂不支持单机模式，请使用连接服务器模式"
		: "当前构建未内置本机服务";
}

function nodePhaseLabel(state: LocalNodeState | null): string {
	if (!state) return "正在读取…";
	switch (state.phase) {
		case "idle":
			return "未加入";
		case "starting":
			return "正在加入…";
		case "running":
			return state.nodeID ? `已加入（${state.nodeID}）` : "已加入";
		case "stopped":
			return "已停止";
	}
}

const pollIntervalMs = 1000;
const pollTimeoutMs = 30_000;

function wait(ms: number): Promise<void> {
	return new Promise((resolve) => setTimeout(resolve, ms));
}

export function DesktopModeSettings({ onReload }: { onReload?: () => void }) {
	const { client } = useControlApi();
	const bridge = getDesktopBridge();
	const [modeState, setModeState] = useState<DesktopModeState | null>(null);
	const [nodeState, setNodeState] = useState<LocalNodeState | null>(null);
	const [busyAction, setBusyAction] = useState<"mode" | "join" | "stop" | null>(null);
	const [error, setError] = useState<string | null>(null);
	const [notice, setNotice] = useState<string | null>(null);
	const [modeTarget, setModeTarget] = useState<DesktopMode | null>(null);
	const [stopDialogOpen, setStopDialogOpen] = useState(false);

	useEffect(() => {
		if (!bridge?.getMode) return;
		let cancelled = false;
		void bridge
			.getMode()
			.then(async (next) => {
				if (cancelled) return;
				setModeState(next);
				if (next.mode === "remote" && bridge.getLocalNodeState) {
					const localState = await bridge
						.getLocalNodeState()
						.catch(() => ({ phase: "idle" as const }));
					if (!cancelled) setNodeState(localState);
				}
			})
			.catch((caught) => {
				if (!cancelled) {
					setError(caught instanceof Error ? caught.message : "读取桌面运行模式失败");
				}
			});
		return () => {
			cancelled = true;
		};
	}, [bridge]);

	if (!bridge?.getMode) return null;

	const reload = () => {
		if (onReload) onReload();
		else window.location.reload();
	};

	const confirmModeSwitch = async () => {
		if (!modeTarget || busyAction) return;
		setBusyAction("mode");
		setError(null);
		setNotice(null);
		try {
			await bridge.setMode?.(modeTarget);
			// 清掉渲染层旧地址，避免 reload 时把它重新上报覆盖刚切换的模式。
			clearServerBaseURL();
			setModeTarget(null);
			reload();
		} catch (caught) {
			setModeTarget(null);
			setError(caught instanceof Error ? caught.message : "切换运行模式失败");
		} finally {
			setBusyAction(null);
		}
	};

	const pollLocalNode = async (initial: LocalNodeState): Promise<LocalNodeState> => {
		let current = initial;
		const deadline = Date.now() + pollTimeoutMs;
		while (current.phase === "starting" && Date.now() < deadline) {
			await wait(pollIntervalMs);
			const next = await bridge.getLocalNodeState?.().catch(() => null);
			if (!next) break;
			current = next;
			setNodeState(next);
		}
		return current;
	};

	const joinLocalNode = async () => {
		if (busyAction) return;
		setBusyAction("join");
		setError(null);
		setNotice(null);
		try {
			const claim = await client.createClaim();
			const joined = await bridge.joinLocalNode?.(claim.code);
			if (!joined) throw new Error("无法启动本机节点");
			setNodeState(joined);
			const final = await pollLocalNode(joined);
			if (final.phase === "running") {
				setNotice("已加入控制面，节点已出现在节点列表。");
			} else if (final.phase === "starting") {
				setNotice("正在启动本机节点，稍后可在节点列表查看。");
			} else {
				setError("本机节点未成功启动，请稍后重试或查看日志。");
			}
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "加入控制面失败");
		} finally {
			setBusyAction(null);
		}
	};

	const stopLocalNode = async () => {
		if (busyAction) return;
		setStopDialogOpen(false);
		setBusyAction("stop");
		setError(null);
		setNotice(null);
		try {
			const result = await bridge.stopLocalNode?.();
			setNodeState({ phase: "idle" });
			if (!result?.nodeID) {
				setNotice("本机节点已停止。未找到节点 ID，如节点列表仍有记录请手动删除。");
				return;
			}
			try {
				await client.deleteNode(result.nodeID);
				setNotice("已停止本机节点并删除控制面节点记录。");
			} catch (caught) {
				setError(
					`本机节点已停止，但删除控制面节点记录失败：${
						caught instanceof Error ? caught.message : "未知错误"
					}`,
				);
			}
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "停止本机节点失败");
		} finally {
			setBusyAction(null);
		}
	};

	const mode: DesktopMode = modeState?.mode === "local" ? "local" : "remote";
	const localAvailable = modeState?.localAvailable ?? false;
	const platform = modeState?.platform ?? "web";
	const targetMode: DesktopMode = mode === "local" ? "remote" : "local";

	return (
		<>
			<section className="lework-card max-w-2xl space-y-4 p-5">
				<div className="flex items-start justify-between gap-4">
					<div className="min-w-0">
						<h2 className="lework-card-title">运行模式</h2>
						<p className="mt-1 text-sm font-medium text-[var(--lework-text-strong)]">
							{modeState ? `当前：${modeLabel(mode)}` : "正在读取运行模式…"}
						</p>
						<p className="mt-1 lework-text-caption">
							切换会停止当前模式的服务并重新加载，另一种模式的数据会保留。
						</p>
					</div>
					<Button
						variant="outline"
						size="sm"
						disabled={!modeState || busyAction !== null}
						onClick={() => setModeTarget(targetMode)}
					>
						{mode === "local" ? <Server className="size-3.5" /> : <Monitor className="size-3.5" />}
						{mode === "local" ? "切换到连接服务器模式" : "切换到单机模式"}
					</Button>
				</div>
			</section>

			{mode === "remote" ? (
				<section className="lework-card max-w-2xl space-y-4 p-5">
					<div className="flex items-start justify-between gap-4">
						<div className="min-w-0">
							<h2 className="lework-card-title">本机节点</h2>
							<p className="mt-1 lework-text-caption">
								将本机加入当前控制面，节点随桌面应用启动和退出。
							</p>
							<p className="mt-2 flex items-center gap-1.5 text-sm text-[var(--lework-text-strong)]">
								<span>状态：</span>
								{nodePhaseLabel(nodeState)}
								{busyAction === "join" || nodeState?.phase === "starting" ? (
									<Loader2 className="size-3.5 animate-spin" />
								) : null}
							</p>
						</div>
						{nodeState?.phase === "running" ? (
							<Button
								variant="outline"
								size="sm"
								disabled={busyAction !== null}
								onClick={() => setStopDialogOpen(true)}
							>
								<Power className="size-3.5" />
								停止本机节点
							</Button>
						) : (
							<Button
								size="sm"
								disabled={busyAction !== null || !localAvailable || !bridge.joinLocalNode}
								onClick={() => void joinLocalNode()}
							>
								{busyAction === "join" ? <Loader2 className="size-3.5 animate-spin" /> : null}
								将本机加入控制面
							</Button>
						)}
					</div>
					{!localAvailable ? (
						<p className="text-xs text-[var(--lework-text-muted)]">
							{platform === "darwin" ? "macOS 暂不支持启动本机节点" : "当前构建未内置本机节点程序"}
						</p>
					) : null}
					{notice ? <p className="text-xs text-[var(--lework-success)]">{notice}</p> : null}
					{error ? <p className="text-xs text-[var(--lework-danger)]">{error}</p> : null}
				</section>
			) : null}

			<Dialog open={modeTarget !== null} onOpenChange={(open) => !open && setModeTarget(null)}>
				<DialogContent className="max-w-sm">
					<DialogHeader>
						<DialogTitle>切换运行模式</DialogTitle>
						<DialogDescription>
							{modeTarget
								? `确定切换到${modeLabel(modeTarget)}吗？当前模式的服务会停止并重新加载，另一种模式的数据会保留。`
								: ""}
						</DialogDescription>
					</DialogHeader>
					{modeTarget === "local" && !localAvailable ? (
						<p className="text-xs text-[var(--lework-danger)]">
							{unsupportedLocalReason(platform)}
						</p>
					) : null}
					<DialogFooter>
						<Button variant="outline" onClick={() => setModeTarget(null)}>
							取消
						</Button>
						<Button
							disabled={busyAction !== null || (modeTarget === "local" && !localAvailable)}
							onClick={() => void confirmModeSwitch()}
						>
							{busyAction === "mode" ? <Loader2 className="size-3.5 animate-spin" /> : null}
							确认切换
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>

			<Dialog open={stopDialogOpen} onOpenChange={setStopDialogOpen}>
				<DialogContent className="max-w-sm">
					<DialogHeader>
						<DialogTitle>停止本机节点</DialogTitle>
						<DialogDescription>
							停止后将断开本机节点并删除控制面上的节点记录，确定继续吗？
						</DialogDescription>
					</DialogHeader>
					<DialogFooter>
						<Button variant="outline" onClick={() => setStopDialogOpen(false)}>
							取消
						</Button>
						<Button
							variant="destructive"
							disabled={busyAction !== null}
							onClick={() => void stopLocalNode()}
						>
							{busyAction === "stop" ? <Loader2 className="size-3.5 animate-spin" /> : null}
							确认停止
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</>
	);
}
