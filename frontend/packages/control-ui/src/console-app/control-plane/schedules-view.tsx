"use client";

import type { NodeView, ProjectSummary, Schedule } from "@lework/api";
import { Button } from "@lework/ui/components/ui/button";
import { CalendarClock, RefreshCw } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { PageHeader } from "../../components/page-header";
import { useControlApi } from "../../context";
import { cadenceLabel, lastRunLabel } from "./schedule-model";

function formatNextRun(value: string | null): string {
	if (!value) return "未排期";
	const at = new Date(value);
	if (Number.isNaN(at.getTime())) return "";
	return at.toLocaleString("zh-CN", {
		month: "numeric",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
	});
}

/**
 * SchedulesView 把所有项目的定时计划收在一页。
 *
 * 计划仍属于具体项目，这里只做只读聚合与启停；创建与编辑留在项目页，
 * 避免两处维护同一份表单。状态以控制面为准，变更后整表重拉。
 */
export function SchedulesView() {
	const { client } = useControlApi();
	const [schedules, setSchedules] = useState<Schedule[]>([]);
	const [projects, setProjects] = useState<ProjectSummary[]>([]);
	const [nodes, setNodes] = useState<NodeView[]>([]);
	const [loading, setLoading] = useState(true);
	const [error, setError] = useState<string | null>(null);
	const [busy, setBusy] = useState<string | null>(null);

	const load = useCallback(async () => {
		try {
			const [list, projectList, nodeList] = await Promise.all([
				client.listSchedules(),
				client.listProjects(),
				client.listNodes(),
			]);
			setSchedules(list);
			setProjects(projectList);
			setNodes(nodeList);
			setError(null);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法加载定时任务");
		} finally {
			setLoading(false);
		}
	}, [client]);

	useEffect(() => {
		void load();
	}, [load]);

	const projectLabels = useMemo(
		() => new Map(projects.map((project) => [project.key, project.alias || project.canonical])),
		[projects],
	);
	const nodeNames = useMemo(() => new Map(nodes.map((node) => [node.id, node.name])), [nodes]);
	const projectNodeNames = useMemo(
		() =>
			new Map(
				projects.map((project) => [
					project.key,
					project.nodes
						.map((item) => nodeNames.get(item.node_id) ?? item.node_id)
						.join("、"),
				]),
			),
		[projects, nodeNames],
	);

	const toggle = async (schedule: Schedule, enabled: boolean) => {
		setBusy(schedule.id);
		setError(null);
		try {
			await client.updateSchedule(schedule.id, { enabled });
			await load();
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法更新计划");
		} finally {
			setBusy(null);
		}
	};

	return (
		<div className="lework-page">
			<PageHeader
				icon={<CalendarClock className="size-4" />}
				title="定时任务"
				description="所有项目的计划集中在这里，创建与编辑仍在项目页。"
			/>

			<div className="lework-page-body">
				<div className="flex justify-end">
					<Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
						<RefreshCw className={loading ? "size-3.5 animate-spin" : "size-3.5"} />
						刷新
					</Button>
				</div>
				{error ? (
					<p
						role="alert"
						className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
					>
						{error}
					</p>
				) : null}
				{loading ? (
					<p className="text-xs text-[var(--lework-text-subtle)]">正在加载定时任务…</p>
				) : schedules.length === 0 ? (
					<p className="text-xs text-[var(--lework-text-subtle)]">还没有定时任务</p>
				) : (
					<div className="lework-card overflow-hidden">
						{schedules.map((schedule) => (
							<div
								key={schedule.id}
								className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b px-3 py-2 last:border-b-0"
							>
								<span className="min-w-24 flex-1 truncate text-xs font-medium">{schedule.name}</span>
								<span className="shrink-0 text-xs text-[var(--lework-text-muted)]">
									{projectLabels.get(schedule.project_key) ?? schedule.project_key}
								</span>
								<span className="shrink-0 text-xs text-[var(--lework-text-subtle)]">
									{projectNodeNames.get(schedule.project_key) || "无节点"}
								</span>
								<span className="shrink-0 text-xs text-[var(--lework-text-muted)]">
									{cadenceLabel(schedule)}
								</span>
								<span className="shrink-0 text-xs text-[var(--lework-text-subtle)]">
									下次 {formatNextRun(schedule.next_run_at)}
								</span>
								<span className="shrink-0 text-xs text-[var(--lework-text-subtle)]">
									{lastRunLabel(schedule.last_run ?? undefined)}
								</span>
								<label className="flex shrink-0 items-center gap-1 text-xs">
									<input
										type="checkbox"
										aria-label={`启用 ${schedule.name}`}
										checked={schedule.enabled}
										disabled={busy === schedule.id}
										onChange={(event) => void toggle(schedule, event.target.checked)}
									/>
									<span className="text-[var(--lework-text-muted)]">启用</span>
								</label>
							</div>
						))}
					</div>
				)}
			</div>
		</div>
	);
}
