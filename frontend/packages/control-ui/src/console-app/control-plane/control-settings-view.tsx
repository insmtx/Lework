"use client";

import { readServerBaseURL } from "@lework/store";
import { Button } from "@lework/ui/components/ui/button";
import { Loader2, Server } from "lucide-react";
import { useEffect, useState } from "react";
import { ControlServerAddressDialog } from "../../components/control-server-address-dialog";
import { useControlApi } from "../../context";

type Status = "checking" | "connected" | "failed";

/**
 * ControlSettingsView 是 Web 与桌面共用的设置页：账号、服务地址与连接状态。
 *
 * 地址存在 @lework/store；桌面端由主进程把 /v1 与 /api 反代到同一台控制面，
 * 改完必须整页 reload，模块级的 API_BASE_URL 才会重新求值。
 */
export function ControlSettingsView({
	editableAddress,
	onReload,
}: {
	editableAddress?: boolean;
	onReload?: () => void;
}) {
	const { client } = useControlApi();
	const [account, setAccount] = useState("未登录");
	const [serverAddress, setServerAddress] = useState<string | null>(null);
	const [status, setStatus] = useState<Status>("checking");
	const [addressDialogOpen, setAddressDialogOpen] = useState(false);

	// 只在挂载时探测一次，顺便在客户端读地址，避免 SSR 与 localStorage 不一致。
	useEffect(() => {
		let cancelled = false;
		setServerAddress(readServerBaseURL());
		void client.me().then(
			(me) => {
				if (cancelled) return;
				setAccount(me.user?.email ?? "本机管理员");
				setStatus("connected");
			},
			() => {
				if (cancelled) return;
				setAccount("未登录");
				setStatus("failed");
			},
		);
		return () => {
			cancelled = true;
		};
	}, []);

	const logout = async () => {
		try {
			await client.logout();
		} catch {
			// 会话可能已过期；退出后仍要刷新回登录态。
		}
		if (onReload) onReload();
		else window.location.reload();
	};

	return (
		<div className="flex h-full min-h-0 flex-col overflow-y-auto bg-[var(--lework-app-bg)]">
			<header className="shrink-0 border-b border-[var(--lework-control-border)] bg-white px-6 py-5">
				<div className="flex items-center gap-2">
					<Server className="size-5 text-[var(--lework-primary)]" />
					<h1 className="text-lg font-semibold text-[var(--lework-text-strong)]">设置</h1>
				</div>
				<p className="mt-1 text-sm text-[var(--lework-text-muted)]">
					查看当前账号、服务地址与连接状态。
				</p>
			</header>

			<div className="min-h-0 flex-1 p-6">
				<section className="max-w-2xl space-y-5 rounded-2xl border border-[var(--lework-control-border)] bg-white p-5 shadow-sm">
					<div className="flex items-start justify-between gap-4">
						<div className="min-w-0">
							<p className="text-xs text-[var(--lework-text-muted)]">账号</p>
							<p className="mt-1 truncate text-sm font-medium text-[var(--lework-text-strong)]">
								{account}
							</p>
						</div>
						<Button variant="outline" size="sm" onClick={() => void logout()}>
							退出登录
						</Button>
					</div>

					<div className="min-w-0">
						<p className="text-xs text-[var(--lework-text-muted)]">服务地址</p>
						<p className="mt-1 break-all font-mono text-sm text-[var(--lework-text)]">
							{serverAddress ?? "由部署/主进程配置决定"}
						</p>
					</div>

					<div className="flex items-start justify-between gap-4">
						<div>
							<p className="text-xs text-[var(--lework-text-muted)]">连接状态</p>
							<p className="mt-1 flex items-center gap-1.5 text-sm text-[var(--lework-text-strong)]">
								{status === "checking" ? (
									<>
										<Loader2 className="size-3.5 animate-spin" /> 正在连接
									</>
								) : status === "connected" ? (
									"已连接"
								) : (
									"连接失败"
								)}
							</p>
						</div>
						{editableAddress === true ? (
							<Button variant="outline" size="sm" onClick={() => setAddressDialogOpen(true)}>
								修改服务地址
							</Button>
						) : null}
					</div>
				</section>
			</div>

			{editableAddress === true ? (
				<ControlServerAddressDialog
					open={addressDialogOpen}
					onOpenChange={setAddressDialogOpen}
					onSaved={onReload}
				/>
			) : null}
		</div>
	);
}
