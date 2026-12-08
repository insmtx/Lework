"use client";

import { consoleRoutes } from "@lework/control-ui";
import { useRouter } from "next/navigation";
import { useEffect } from "react";

// 静态导出不能写服务端重定向；旧的一级入口在客户端跳到节点列表。
export default function ModelsPage() {
	const router = useRouter();
	useEffect(() => router.replace(consoleRoutes.nodes), [router]);
	return null;
}
