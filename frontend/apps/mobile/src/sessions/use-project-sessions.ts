import type { ProjectSummary, Session } from "@lework/api";
import { useCallback, useEffect, useMemo, useState } from "react";

import { createClient } from "../api/client";
import { findProjectForSession } from "../projects/model";
import type { Settings } from "../settings/settings";
import { type ProjectSessionRef, sortSessionsByActivity } from "./select";

export interface ProjectSessionsState {
	rows: ProjectSessionRef[];
	loading: boolean;
	error: string | null;
	refresh: () => void;
}

/**
 * useProjectSessions 并发拉取项目所在节点的会话并过滤出该项目。
 *
 * 单个节点失败只影响它自己；全部失败才报错，避免一个离线节点让整个
 * 项目页变成错误页。
 */
export function useProjectSessions(
	settings: Settings | null,
	project: ProjectSummary | null,
	nodeIDs: string[],
	isArchived?: (nodeID: string, sessionID: string) => boolean,
): ProjectSessionsState {
	const [fetchedRows, setFetchedRows] = useState<ProjectSessionRef[]>([]);
	const [loading, setLoading] = useState(false);
	const [error, setError] = useState<string | null>(null);

	const nodeKey = nodeIDs.join(",");

	const refresh = useCallback(() => {
		if (!settings || !project) {
			setFetchedRows([]);
			return;
		}
		const targets = nodeKey ? nodeKey.split(",") : [];
		if (targets.length === 0) {
			setFetchedRows([]);
			return;
		}

		setLoading(true);
		setError(null);
		const client = createClient(settings);
		let okCount = 0;
		void Promise.all(
			targets.map(async (nodeID): Promise<ProjectSessionRef[]> => {
				try {
					const sessions: Session[] = await client.listSessions(nodeID);
					okCount += 1;
					return sessions.map((session) => ({ nodeID, session }));
				} catch {
					return [];
				}
			}),
		)
			.then((groups) => {
				if (okCount === 0) setError("无法读取节点会话");
				const all = groups.flat();
				setFetchedRows(
					all.filter(
						(ref) => findProjectForSession(ref.session, [project], ref.nodeID)?.key === project.key,
					),
				);
			})
			.finally(() => setLoading(false));
	}, [settings, project, nodeKey]);

	// 归档只改变排序，不需要重新拉取会话：把排序放在派生层，切换归档不触发请求。
	const rows = useMemo(
		() =>
			sortSessionsByActivity(
				fetchedRows,
				isArchived ? (ref) => isArchived(ref.nodeID, ref.session.id) : undefined,
			),
		[fetchedRows, isArchived],
	);

	useEffect(() => {
		refresh();
	}, [refresh]);

	return { rows, loading, error, refresh };
}
