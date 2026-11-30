import {
	archivedSessionKeys,
	isSessionArchived,
	sessionArchiveKey,
	sessionArchiveValue,
	withSessionArchived,
} from "@lework/api";
import { useCallback, useEffect, useMemo, useState } from "react";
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
 * 归档只影响侧栏排序与样式，不是关键路径：偏好读取失败时保持空集合，
 * 不把错误抛进控制台页面。
 */
export function useSessionArchive(client: ApiClient): SessionArchiveState {
	const [preferences, setPreferences] = useState<Record<string, string>>({});
	const archived = useMemo(() => archivedSessionKeys(preferences), [preferences]);

	const reload = useCallback(() => {
		void client
			.getPreferences()
			.then((next) => setPreferences(next))
			.catch(() => {
				// 读取失败保留当前集合（初始为空），归档状态不影响会话操作。
			});
	}, [client.getPreferences]);

	useEffect(() => {
		reload();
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
