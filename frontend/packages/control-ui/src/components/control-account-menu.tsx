"use client";

import { LogOut, UserRound } from "lucide-react";
import { useEffect, useState } from "react";
import { useControlApi } from "../context";
import { clearDesktopLocalNodeIdentity } from "./desktop-mode-settings";

/**
 * ControlAccountMenu 是五入口侧栏底部的账号区。
 *
 * 身份来自控制面本身：挂载时问一次 /me，退出登录后整页 reload，让
 * ConsoleShell 的 gate 和 API 客户端一起重新求值。
 */
export function ControlAccountMenu() {
	const { client } = useControlApi();
	const [label, setLabel] = useState("本机管理员");

	useEffect(() => {
		let cancelled = false;
		void client.me().then(
			(me) => {
				if (!cancelled) setLabel(me.user?.email?.trim() || "本机管理员");
			},
			() => {
				// 门禁已经处理未登录/不可达；这里保留默认文案即可。
			},
		);
		return () => {
			cancelled = true;
		};
	}, [client.me]);

	const logout = async () => {
		try {
			await client.logout();
		} catch {
			// 会话可能已过期；退出后仍要刷新回登录态。
		}
		await clearDesktopLocalNodeIdentity();
		window.location.reload();
	};

	return (
		<div className="flex min-w-0 items-center gap-1 rounded-md px-2 py-1.5">
			<UserRound className="size-4 shrink-0 text-[var(--lework-text-subtle)]" />
			<span
				className="lework-sidebar-expandable min-w-0 flex-1 truncate text-sm text-[var(--lework-text)]"
				title={label}
			>
				{label}
			</span>
			<button
				type="button"
				className="flex size-6 shrink-0 items-center justify-center rounded-md text-[var(--lework-text-subtle)] transition-colors hover:bg-black/5 hover:text-[var(--lework-text-strong)]"
				aria-label="退出登录"
				title="退出登录"
				onClick={() => void logout()}
			>
				<LogOut className="size-4" />
			</button>
		</div>
	);
}
