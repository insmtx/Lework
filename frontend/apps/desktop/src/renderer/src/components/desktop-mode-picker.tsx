import { Button } from "@lework/ui/components/ui/button";
import { CheckCircle2, Loader2, Server, WifiOff } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import type { DesktopMode, DesktopModeState } from "../../../shared/desktop-config";

export function DesktopModePicker(props: {
	localAvailable: boolean;
	platform: string;
	busy: boolean;
	error?: string | null;
	onSelect: (mode: DesktopMode) => void;
}) {
	const { localAvailable, platform, busy, error, onSelect } = props;
	const unsupportedReason =
		platform === "darwin"
			? "macOS 暂不支持单机模式，请使用连接服务器模式"
			: "当前构建未内置本机服务";

	return (
		<div className="flex min-h-screen items-center justify-center bg-slate-50 px-4 py-10">
			<div className="w-full max-w-3xl space-y-6">
				<div className="space-y-2 text-center">
					<h1 className="text-2xl font-semibold tracking-tight text-slate-950">
						选择 Lework 使用方式
					</h1>
					<p className="text-sm text-slate-500">之后可以在设置中切换，两种模式的数据互不影响。</p>
				</div>

				<div className="grid gap-4 md:grid-cols-2">
					<div className="flex flex-col justify-between gap-4 rounded-2xl border border-slate-200 bg-white p-5 shadow-sm">
						<div className="space-y-2">
							<div className="flex items-center gap-2 text-base font-semibold text-slate-950">
								<WifiOff className="size-4" />
								单机模式
							</div>
							<p className="text-sm leading-6 text-slate-500">
								本机运行完整控制面与本机节点，仅本机访问，数据保存在本机。
							</p>
						</div>
						<div className="space-y-2">
							<Button
								className="w-full"
								disabled={!localAvailable || busy}
								onClick={() => onSelect("local")}
							>
								{busy ? (
									<Loader2 className="size-4 animate-spin" />
								) : (
									<CheckCircle2 className="size-4" />
								)}
								使用单机模式
							</Button>
							{!localAvailable ? (
								<p className="text-xs text-slate-400">{unsupportedReason}</p>
							) : null}
						</div>
					</div>

					<div className="flex flex-col justify-between gap-4 rounded-2xl border border-slate-200 bg-white p-5 shadow-sm">
						<div className="space-y-2">
							<div className="flex items-center gap-2 text-base font-semibold text-slate-950">
								<Server className="size-4" />
								连接服务器模式
							</div>
							<p className="text-sm leading-6 text-slate-500">
								连接已有 Lework 控制面，登录后可将本机加入为节点。
							</p>
						</div>
						<div className="space-y-2">
							<Button
								className="w-full"
								variant="outline"
								disabled={busy}
								onClick={() => onSelect("remote")}
							>
								<Server className="size-4" />
								连接服务器
							</Button>
						</div>
					</div>
				</div>

				{error ? <p className="text-center text-sm text-red-500">{error}</p> : null}
			</div>
		</div>
	);
}

/** 未配置模式时挡在控制台之前，避免先请求默认服务器再弹选择页。 */
export function DesktopModeGate({ children }: { children: ReactNode }) {
	const bridge = typeof window !== "undefined" ? window.leworkDesktop : undefined;
	const [state, setState] = useState<DesktopModeState | null>(() =>
		bridge?.getMode ? null : { mode: "remote", localAvailable: false, platform: "web" },
	);
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState<string | null>(null);

	useEffect(() => {
		if (!bridge?.getMode) return;
		let cancelled = false;
		void bridge
			.getMode()
			.then((next) => {
				if (!cancelled) setState(next);
			})
			.catch(() => {
				if (!cancelled) {
					setState({ mode: "remote", localAvailable: false, platform: "web" });
				}
			});
		return () => {
			cancelled = true;
		};
	}, [bridge]);

	if (!state) {
		return (
			<div className="flex min-h-screen items-center justify-center bg-slate-50">
				<Loader2 className="size-5 animate-spin text-slate-400" />
			</div>
		);
	}
	if (state.mode !== "unconfigured") return children;

	const select = async (mode: DesktopMode) => {
		if (!bridge?.setMode) return;
		setBusy(true);
		setError(null);
		try {
			await bridge.setMode(mode);
			window.location.reload();
		} catch (reason) {
			setError(reason instanceof Error ? reason.message : String(reason));
			setBusy(false);
		}
	};

	return (
		<DesktopModePicker
			localAvailable={state.localAvailable}
			platform={state.platform}
			busy={busy}
			error={error}
			onSelect={select}
		/>
	);
}
