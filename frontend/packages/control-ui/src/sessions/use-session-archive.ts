import {
	archivedSessionKeys,
	isSessionArchived,
	sessionArchiveKey,
	sessionArchiveValue,
	withSessionArchived,
} from "@lework/api";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ApiClient } from "../types";

export interface SessionArchiveState {
	archived: ReadonlySet<string>;
	isArchived: (nodeID: string, sessionID: string) => boolean;
	isMarkedArchived: (nodeID: string, sessionID: string) => boolean;
	setArchived: (nodeID: string, sessionID: string, archived: boolean) => Promise<void>;
	reload: () => void;
}

/**
 * useSessionArchive 把会话归档标记落在用户偏好里，控制面与移动端共用同一组键。
 *
 * preferences 是点击后的乐观状态，只负责行上的即时标记；settled 只在重新读取
 * 偏好时更新，决定排序与名额分配。点归档因此不会立刻把行从当前位置抽走，
 * 等下次进入页面（组件重新挂载）或手动 reload 后才落到归档区。
 *
 * 归档只影响侧栏排序与样式，不是关键路径：偏好读取失败时保留上一次已知集合
 * （初始为空），不把错误抛进控制台页面。
 */
export function useSessionArchive(client: ApiClient): SessionArchiveState {
	const [preferences, setPreferences] = useState<Record<string, string>>({});
	const [settled, setSettled] = useState<Record<string, string>>({});
	const marked = useMemo(() => archivedSessionKeys(preferences), [preferences]);
	const archived = useMemo(() => archivedSessionKeys(settled), [settled]);

	// 每次 reload 递增代号；在途响应只在仍是最新请求时落地，避免旧结果覆盖新状态。
	const requestID = useRef(0);

	const reload = useCallback(() => {
		const id = ++requestID.current;
		void client
			.getPreferences()
			.then((next) => {
				if (id === requestID.current) {
					setPreferences(next);
					setSettled(next);
				}
			})
			.catch(() => {
				// 读取失败保留上一次已知集合（初始为空），归档状态不影响会话操作。
			});
	}, [client.getPreferences]);

	useEffect(() => {
		reload();
		return () => {
			// 卸载后丢弃在途响应，避免过期结果落地。
			requestID.current += 1;
		};
	}, [reload]);

	const isArchived = useCallback(
		(nodeID: string, sessionID: string) => isSessionArchived(archived, nodeID, sessionID),
		[archived],
	);

	const isMarkedArchived = useCallback(
		(nodeID: string, sessionID: string) => isSessionArchived(marked, nodeID, sessionID),
		[marked],
	);

	const setArchived = useCallback(
		async (nodeID: string, sessionID: string, next: boolean) => {
			const key = sessionArchiveKey(nodeID, sessionID);
			const previous = preferences[key];
			// 先本地生效；失败按旧值回滚，不能取反：从未归档过的会话会被误标为已归档。
			setPreferences((current) => withSessionArchived(current, nodeID, sessionID, next));
			try {
				await client.setPreference(key, sessionArchiveValue(next));
			} catch {
				setPreferences((current) => {
					const restored = { ...current };
					if (previous === undefined) delete restored[key];
					else restored[key] = previous;
					return restored;
				});
			}
		},
		[client.setPreference, preferences],
	);

	return { archived, isArchived, isMarkedArchived, setArchived, reload };
}
