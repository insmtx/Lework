"use client";

import type { ApiClient, Catalog } from "@lework/api";
import { useEffect, useState } from "react";

/**
 * useCatalog 拉取当前节点、当前目录的可用技能与命令。
 *
 * 选择器是增强能力：任何失败都只让 catalog 保持 undefined（组件据此隐藏），
 * 不能把错误冒泡到会话页。
 */
export function useCatalog(
	client: ApiClient | null | undefined,
	nodeID: string,
	directory: string | undefined,
	enabled: boolean,
): { catalog: Catalog | undefined; loading: boolean } {
	const [catalog, setCatalog] = useState<Catalog>();
	const [loading, setLoading] = useState(false);

	useEffect(() => {
		if (!client || !nodeID || !directory || !enabled) {
			setCatalog(undefined);
			setLoading(false);
			return;
		}
		// 旧控制面客户端没有 listCatalog：按「不支持」处理，而不是让异常打断会话页。
		const listCatalog = client.listCatalog as ApiClient["listCatalog"] | undefined;
		if (typeof listCatalog !== "function") {
			setCatalog(undefined);
			setLoading(false);
			return;
		}
		let cancelled = false;
		// 目录/节点变化时先清掉旧目录的目录表，避免用户选到新目录里不存在的命令。
		setCatalog(undefined);
		setLoading(true);
		listCatalog(nodeID, directory)
			.then((next) => {
				if (!cancelled) setCatalog(next);
			})
			.catch(() => {
				if (!cancelled) setCatalog(undefined);
			})
			.finally(() => {
				if (!cancelled) setLoading(false);
			});
		return () => {
			cancelled = true;
		};
	}, [client, nodeID, directory, enabled]);

	return { catalog, loading };
}
