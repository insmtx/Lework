import { useCallback, useEffect, useState } from "react";
import type { SessionRef } from "../projects/model";
import type { ApiClient } from "../types";

export interface WorkspaceSessionsResult {
	sessions: SessionRef[];
	error: string | null;
}

/**
 * fetchWorkspaceSessions 并发拉取各节点会话。
 *
 * 单个节点离线不应拖垮整个工作区，所以用 allSettled 跳过失败节点；
 * 只有全部节点都失败时才算错误。
 */
export async function fetchWorkspaceSessions(
	client: ApiClient,
	nodeIDs: string[],
): Promise<WorkspaceSessionsResult> {
	if (nodeIDs.length === 0) return { sessions: [], error: null };
	const results = await Promise.allSettled(
		nodeIDs.map(async (nodeID) => ({ nodeID, sessions: await client.listSessions(nodeID) })),
	);
	const sessions: SessionRef[] = [];
	let okCount = 0;
	for (const result of results) {
		if (result.status !== "fulfilled") continue;
		okCount += 1;
		for (const session of result.value.sessions) {
			sessions.push({ nodeID: result.value.nodeID, session });
		}
	}
	return { sessions, error: okCount === 0 ? "无法读取节点会话" : null };
}

export interface WorkspaceSessionsState extends WorkspaceSessionsResult {
	loading: boolean;
	/** 最近一次拉取对应的节点集合；用来判断会话列表是否已覆盖当前在线节点。 */
	loadedKey: string | null;
	refresh: () => void;
}

/**
 * useWorkspaceSessions 在节点集合或 refresh 变化时拉取会话。
 *
 * 依赖用 join 后的 key 而不是数组引用：调用方每次渲染都会传新数组，
 * 依赖引用会无限重跑。cancelled 标记丢弃过期响应，避免刷新竞态覆盖新结果。
 */
export function useWorkspaceSessions(client: ApiClient, nodeIDs: string[]): WorkspaceSessionsState {
	const [state, setState] = useState<WorkspaceSessionsResult>({ sessions: [], error: null });
	const [loading, setLoading] = useState(true);
	const [loadedKey, setLoadedKey] = useState<string | null>(null);
	const [token, setToken] = useState(0);
	const key = nodeIDs.join(",");

	useEffect(() => {
		let cancelled = false;
		setLoading(true);
		void fetchWorkspaceSessions(client, nodeIDs).then((result) => {
			if (cancelled) return;
			setState(result);
			setLoading(false);
			setLoadedKey(key);
		});
		return () => {
			cancelled = true;
		};
		// nodeIDs 内容变化已由 key 体现，不依赖数组引用。
	}, [client, key, token]);

	const refresh = useCallback(() => setToken((value) => value + 1), []);

	return { ...state, loading, loadedKey, refresh };
}
