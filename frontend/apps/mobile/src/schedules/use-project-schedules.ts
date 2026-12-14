import type { Schedule, ScheduleInput, ScheduleRun } from "@lework/api";
import { useCallback, useEffect, useMemo, useState } from "react";

import { createClient } from "../api/client";
import type { Settings } from "../settings/settings";
import { projectSchedules } from "./model";

export interface ProjectSchedulesState {
	schedules: Schedule[];
	loading: boolean;
	error: string | null;
	refresh: () => void;
	create: (input: ScheduleInput) => Promise<void>;
	update: (id: string, patch: Partial<ScheduleInput>) => Promise<void>;
	remove: (id: string) => Promise<void>;
	run: (id: string) => Promise<ScheduleRun>;
	/** runs 只在打开计划详情时调用，不进入全局快照。 */
	runs: (id: string, limit?: number) => Promise<ScheduleRun[]>;
}

/**
 * useProjectSchedules 拉取定时计划并提供增删改与立即运行。
 *
 * 控制面接口按用户返回全部计划：传项目键只保留本项目的，传 null 表示要全部
 * （「计划任务」页），传 undefined 表示还没确定项目、先不拉。
 */
export function useProjectSchedules(
	settings: Settings | null,
	projectKey: string | null | undefined,
): ProjectSchedulesState {
	const [fetched, setFetched] = useState<Schedule[]>([]);
	const [loading, setLoading] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const client = useMemo(() => (settings ? createClient(settings) : null), [settings]);

	const refresh = useCallback(() => {
		if (!client || projectKey === undefined) {
			setFetched([]);
			return;
		}
		setLoading(true);
		setError(null);
		client
			.listSchedules()
			.then((all) => setFetched(projectKey ? projectSchedules(all, projectKey) : all))
			.catch((caught: unknown) => {
				setError(caught instanceof Error ? caught.message : "无法加载计划");
			})
			.finally(() => setLoading(false));
	}, [client, projectKey]);

	useEffect(() => {
		refresh();
	}, [refresh]);

	const create = useCallback(
		async (input: ScheduleInput) => {
			if (!client) throw new Error("未连接");
			await client.createSchedule(input);
			refresh();
		},
		[client, refresh],
	);

	const update = useCallback(
		async (id: string, patch: Partial<ScheduleInput>) => {
			if (!client) throw new Error("未连接");
			await client.updateSchedule(id, patch);
			refresh();
		},
		[client, refresh],
	);

	const remove = useCallback(
		async (id: string) => {
			if (!client) throw new Error("未连接");
			await client.deleteSchedule(id);
			refresh();
		},
		[client, refresh],
	);

	const run = useCallback(
		async (id: string) => {
			if (!client) throw new Error("未连接");
			const result = await client.runSchedule(id);
			refresh();
			return result;
		},
		[client, refresh],
	);

	const runs = useCallback(
		async (id: string, limit?: number) => {
			if (!client) throw new Error("未连接");
			return client.listScheduleRuns(id, limit);
		},
		[client],
	);

	return { schedules: fetched, loading, error, refresh, create, update, remove, run, runs };
}
