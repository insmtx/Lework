"use client";

import { createApiClient } from "@lework/api";
import { type AppNavigation, Shell } from "@lework/app-ui";
import { readServerAddress } from "@lework/store";
import { type ReactNode, useEffect, useMemo, useState } from "react";
import { createCachedApiClient } from "../cache/client";
import { resolveNamespace } from "../cache/keys";
import { createCacheStore } from "../cache/kv";
import { useCacheStatus } from "../cache/use-cache-status";
import { ControlAccountMenu } from "../components/control-account-menu";
import { ControlAuthGate } from "../components/control-auth-gate";
import { OfflineBanner } from "../components/offline-banner";
import { type ControlApiContextValue, ControlApiProvider } from "../context";
import { useDisplayPreferences } from "../display-preferences";
import { ConsoleSidebarBridge } from "./console-sidebar";
import { ConsoleWorkspaceProvider } from "./workspace-provider";

/**
 * ConsoleShell 是 Web 与桌面共用的控制台外壳。
 *
 * 唯一一份 API 客户端在这里创建：任何接口撞到 401 都会通过 `onUnauthorized`
 * 递增 authEpoch，重挂 gate 让会话检查再跑一次，页面组件不必各自处理过期。
 * 客户端还套了一层离线缓存，门禁放行后离线也能看最近同步的数据。
 * 宿主只提供导航、加载路径与 PTY 地址，壳本身不读任何路由库。
 *
 * 侧栏数据必须在 Shell 之外、鉴权之后：侧栏跨路由常驻，数据也要跨路由存活。
 */
export function ConsoleShell({
	navigation,
	logoSrc,
	onReload,
	canEditServerAddress,
	ptyUrl,
	eventsUrl,
	onOpenProject,
	children,
}: {
	navigation?: AppNavigation;
	logoSrc?: string;
	onReload?: () => void;
	canEditServerAddress?: boolean;
	ptyUrl?: ControlApiContextValue["ptyUrl"];
	eventsUrl?: string;
	/** 宿主接管项目页跳转时提供；缺省用 workspacePath。 */
	onOpenProject?: (key: string) => void;
	children?: ReactNode;
}) {
	const [authEpoch, setAuthEpoch] = useState(0);
	const cacheStore = useMemo(() => createCacheStore(), []);
	const base = useMemo(
		() => createApiClient({ onUnauthorized: () => setAuthEpoch((n) => n + 1) }),
		[],
	);
	const client = useMemo(
		() =>
			createCachedApiClient(base, cacheStore, () =>
				readServerAddress().then((address) => resolveNamespace(address, window.location.origin)),
			),
		[base, cacheStore],
	);
	const status = useCacheStatus(client.cache);
	// 外壳持有一次显示偏好，保证首次直接打开任意页面也应用字号。
	useDisplayPreferences();

	useEffect(() => {
		void client.cache.pruneStale();
	}, [client]);

	return (
		<ControlApiProvider client={client} cache={client.cache} ptyUrl={ptyUrl} eventsUrl={eventsUrl}>
			<ControlAuthGate
				key={authEpoch}
				canEditServerAddress={canEditServerAddress}
				onReload={onReload}
			>
				<ConsoleWorkspaceProvider navigation={navigation} onOpenProject={onOpenProject}>
					<Shell
						logoSrc={logoSrc}
						navigation={navigation}
						account={<ControlAccountMenu />}
						banner={
							status.offline ? <OfflineBanner lastSyncedAt={status.lastSyncedAt} /> : undefined
						}
					>
						<ConsoleSidebarBridge />
						{children}
					</Shell>
				</ConsoleWorkspaceProvider>
			</ControlAuthGate>
		</ControlApiProvider>
	);
}
