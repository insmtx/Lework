"use client";

import type { ProjectSummary } from "@lework/api";
import { CalendarClock } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { PageHeader } from "../../components/page-header";
import { useControlApi } from "../../context";
import { ScheduleSection } from "./schedule-section";

/**
 * SchedulesView 是「定时任务」汇总页容器。
 *
 * 只负责项目快照与页面导航；新建、编辑、运行、删除与历史都在 ScheduleSection，
 * 与项目页共用同一套管理逻辑。
 */
export function SchedulesView({
	onOpenSession,
}: {
	onOpenSession: (nodeID: string, sessionID: string) => void;
}) {
	const { client } = useControlApi();
	const [projects, setProjects] = useState<ProjectSummary[]>([]);
	const [loading, setLoading] = useState(true);
	const [error, setError] = useState<string | null>(null);

	const load = useCallback(async () => {
		try {
			setProjects(await client.listProjects());
			setError(null);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法加载项目");
		} finally {
			setLoading(false);
		}
	}, [client]);

	useEffect(() => {
		void load();
	}, [load]);

	return (
		<div className="lework-page">
			<PageHeader
				icon={<CalendarClock className="size-4" />}
				title="定时任务"
				description="所有项目的计划集中在这里，可以直接新建、编辑、运行、删除与查看执行记录。"
			/>

			<div className="lework-page-body">
				{error ? (
					<p
						role="alert"
						className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
					>
						{error}
					</p>
				) : null}
				{loading ? (
					<p className="text-xs text-[var(--lework-text-subtle)]">正在加载项目…</p>
				) : (
					<ScheduleSection projects={projects} onOpenSession={onOpenSession} />
				)}
			</div>
		</div>
	);
}
