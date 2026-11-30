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
	setArchived: (nodeID: string, sessionID: string, archived: boolean) => Promise<void>;
	reload: () => void;
}

/**
 * useSessionArchive 把会话归档标记落在用户偏好里，控制面与移动端共用同一组键。
 *
 * 归档只影响侧栏排序与样式，不是关键路径：偏好读取失败时保留上一次已知集合
 * （初始为空），不把错误抛进控制台页面。
 */
export function useSessionArchive(client: ApiClient): SessionArchiveState {
	const [preferences, setPreferences] = useState<Record<string, string>>({});
	const archived = useMemo(() => archivedSessionKeys(preferences), [preferences]);

	// 每次 reload 递增代号；在途响应只在仍是最新请求时落地，避免旧结果覆盖新状态。
	const requestID = useRef(0);

	const reload = useCallback(() => {
		const id = ++requestID.current;
		void client
			.getPreferences()
			.then((next) => {
				if (id === requestID.current) setPreferences(next);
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

	const setArchived = useCallback(
		async (nodeID: string, sessionID: string, next: boolean) => {
			// 先本地生效，写偏好失败再按相反值回滚，避免按钮卡在旧状态。
			setPreferences((current) => withSessionArchived(current, nodeID, sessionID, next));
			try {
				await client.setPreference(
					sessionArchiveKey(nodeID, sessionID),
					sessionArchiveValue(next),
				);
			} catch {
				setPreferences((current) => withSessionArchived(current, nodeID, sessionID, !next));
			}
		},
		[client.setPreference],
	);

	return { archived, isArchived, setArchived, reload };
}
