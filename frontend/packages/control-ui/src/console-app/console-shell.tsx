"use client";

import { createApiClient } from "@lework/api";
import { type AppNavigation, Shell } from "@lework/app-ui";
import { type ReactNode, useMemo, useState } from "react";
import { ControlAccountMenu } from "../components/control-account-menu";
import { ControlAuthGate } from "../components/control-auth-gate";
import { type ControlApiContextValue, ControlApiProvider } from "../context";

/**
 * ConsoleShell 是 Web 与桌面共用的控制台外壳。
 *
 * 唯一一份 API 客户端在这里创建：任何接口撞到 401 都会通过 `onUnauthorized`
 * 递增 authEpoch，重挂 gate 让会话检查再跑一次，页面组件不必各自处理过期。
 * 宿主只提供导航、加载路径与 PTY 地址，壳本身不读任何路由库。
 */
export function ConsoleShell({
	navigation,
	logoSrc,
	onReload,
	canEditServerAddress,
	ptyUrl,
	eventsUrl,
	children,
}: {
	navigation?: AppNavigation;
	logoSrc?: string;
	onReload?: () => void;
	canEditServerAddress?: boolean;
	ptyUrl?: ControlApiContextValue["ptyUrl"];
	eventsUrl?: string;
	children?: ReactNode;
}) {
	const [authEpoch, setAuthEpoch] = useState(0);
	const client = useMemo(
		() => createApiClient({ onUnauthorized: () => setAuthEpoch((n) => n + 1) }),
		[],
	);

	return (
		<ControlApiProvider client={client} ptyUrl={ptyUrl} eventsUrl={eventsUrl}>
			<ControlAuthGate
				key={authEpoch}
				canEditServerAddress={canEditServerAddress}
				onReload={onReload}
			>
				<Shell logoSrc={logoSrc} navigation={navigation} account={<ControlAccountMenu />}>
					{children}
				</Shell>
			</ControlAuthGate>
		</ControlApiProvider>
	);
}
