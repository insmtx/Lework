"use client";

import { type ReactNode, useEffect, useState } from "react";
import { type AppNavigation, LeftRail } from "./LeftRail";

export function Shell({
	logoSrc,
	navigation,
	account,
	banner,
	children,
}: {
	logoSrc?: string;
	navigation?: AppNavigation;
	account?: ReactNode;
	banner?: ReactNode;
	children?: ReactNode;
}) {
	const [isClientMounted, setIsClientMounted] = useState(false);

	useEffect(() => {
		// 中文注释：客户端挂载后再渲染工作台，确保侧边栏本地偏好不会参与 SSR hydration。
		setIsClientMounted(true);
	}, []);

	if (!isClientMounted) {
		return <div className="lework-app-shell" aria-hidden="true" />;
	}

	return (
		<div className="lework-app-shell">
			<LeftRail logoSrc={logoSrc} navigation={navigation} account={account} />
			<div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
				{banner}
				{children}
			</div>
		</div>
	);
}
