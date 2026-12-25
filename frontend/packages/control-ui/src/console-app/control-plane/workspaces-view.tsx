"use client";

import { filterProjects, type ProjectStatusFilter } from "@lework/api";
import { Badge } from "@lework/ui/components/ui/badge";
import { Button } from "@lework/ui/components/ui/button";
import { Input } from "@lework/ui/components/ui/input";
import { cn } from "@lework/ui/lib/utils";
import {
	Archive,
	ArchiveRestore,
	CloudOff,
	FolderGit2,
	FolderTree,
	Loader2,
	RefreshCw,
	Server,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { PageHeader } from "../../components/page-header";
import { useControlApi } from "../../context";
import { nodeColorStyle } from "../../node-colors";
import { formatRelativeTime } from "../../sidebar/model";
import type { NodeView, ProjectSummary } from "../../types";

function baseName(path: string): string {
	const parts = path.split("/").filter(Boolean);
	return parts[parts.length - 1] ?? path;
}

function workspaceName(project: ProjectSummary): string {
	return project.alias?.trim() || baseName(project.canonical) || project.id;
}

function nodeName(nodes: NodeView[], nodeID: string): string {
	return nodes.find((node) => node.id === nodeID)?.name ?? nodeID.slice(0, 8);
}

/**
 * WorkspacesView 是 PC 的项目入口。
 *
 * 项目由节点上的 Agent 上报：展示 canonical 路径、出现过的节点和主节点。
 * 进入详情用 ProjectView 展示项目概览，会话本身仍在 ControlConsole，
 * 因此审批/Diff/文件/终端不需要在 PC 侧再实现一套。
 */
export function WorkspacesView({
	onOpenWorkspace,
	onOpenNodes,
	onBrowseWorkspace,
}: {
	onOpenWorkspace: (key: string) => void;
	onOpenNodes: () => void;
	onBrowseWorkspace?: (key: string) => void;
}) {
	const { client } = useControlApi();
	const [projects, setProjects] = useState<ProjectSummary[]>([]);
	const [nodes, setNodes] = useState<NodeView[]>([]);
	const [loading, setLoading] = useState(true);
	const [error, setError] = useState<string | null>(null);
	const [query, setQuery] = useState("");
	const [status, setStatus] = useState<ProjectStatusFilter>("all");
	const [nodeID, setNodeID] = useState<string | null>(null);

	const load = useCallback(async () => {
		try {
			const [projectList, nodeList] = await Promise.all([
				client.listProjects(),
				client.listNodes(),
			]);
			setProjects(projectList);
			setNodes(nodeList);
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

	useEffect(() => {
		const timer = setInterval(() => void load(), 20_000);
		return () => clearInterval(timer);
	}, [load]);

	const onlineCount = useMemo(() => nodes.filter((node) => node.connected).length, [nodes]);
	const visibleProjects = useMemo(
		() => filterProjects(projects, { query, status, nodeID }),
		[projects, query, status, nodeID],
	);
	const activeProjects = visibleProjects.filter((project) => !project.archived);
	const archivedProjects = visibleProjects.filter((project) => project.archived);
	const hasFilter = query.trim() !== "" || status !== "all" || nodeID !== null;

	const toggleArchived = async (project: ProjectSummary) => {
		const next = !project.archived;
		setError(null);
		setProjects((current) =>
			current.map((item) => (item.key === project.key ? { ...item, archived: next } : item)),
		);
		try {
			await client.setProjectArchived(project.key, next);
		} catch (caught) {
			setProjects((current) =>
				current.map((item) =>
					item.key === project.key ? { ...item, archived: project.archived } : item,
				),
			);
			setError(caught instanceof Error ? caught.message : "无法更新归档状态");
		}
	};

	const renderProject = (project: ProjectSummary) => {
		const primaryID =
			project.primary_node_id ??
			project.nodes.find((node) => node.online)?.node_id ??
			project.nodes[0]?.node_id ??
			"";
		const primaryNode = project.nodes.find((node) => node.node_id === primaryID);
		const nodeStyle = nodeColorStyle(nodes.find((item) => item.id === primaryID)?.color);
		const onlineNodes = project.nodes.filter((node) => node.online);
		const nodeTitle = project.nodes
			.map((node) => `${nodeName(nodes, node.node_id)}${node.online ? "（在线）" : "（离线）"}`)
			.join("、");
		const activity = project.activity;
		const sessionCount = activity?.session_count ?? 0;
		const activitySummary = [
			activity?.recent_title?.trim(),
			formatRelativeTime(activity?.recent_at),
		]
			.filter(Boolean)
			.join(" · ");
		return (
			<article
				key={project.key}
				className={cn(
					"lework-card lework-card-interactive flex items-center gap-3 px-4 py-3",
					project.archived && "opacity-70",
				)}
			>
				<div className="min-w-0 flex-1">
					<div className="flex min-w-0 items-center gap-2">
						<h2 className="truncate lework-card-title">{workspaceName(project)}</h2>
						{project.archived ? (
							<Badge variant="outline" className="shrink-0">
								已归档
							</Badge>
						) : null}
						{project.vcs ? (
							<Badge variant="secondary" className="shrink-0">
								{project.vcs}
							</Badge>
						) : null}
						<Badge variant="outline" className="shrink-0 tabular-nums">
							{sessionCount} 个会话
						</Badge>
					</div>
					<code title={project.canonical} className="mt-0.5 block truncate lework-text-caption">
						{project.canonical}
					</code>
					{activitySummary ? (
						<p className="mt-0.5 truncate lework-text-caption text-[var(--lework-text-muted)]">
							{activitySummary}
						</p>
					) : null}
				</div>

				{primaryNode ? (
					<span
						title={nodeTitle}
						className="flex max-w-32 shrink-0 items-center gap-1 lework-text-micro text-[var(--lework-text-muted)]"
					>
						<span
							className={cn(
								"size-1.5 shrink-0 rounded-full",
								nodeStyle?.dot ?? "bg-[var(--lework-text-subtle)]",
							)}
						/>
						<span className="truncate">{nodeName(nodes, primaryNode.node_id)}</span>
						{project.nodes.length > 1 ? `+${project.nodes.length - 1}` : null}
					</span>
				) : (
					<span className="shrink-0 lework-text-micro text-[var(--lework-text-subtle)]">
						暂无节点
					</span>
				)}

				<div className="flex shrink-0 items-center gap-1.5">
					<Button
						variant="ghost"
						size="icon-sm"
						aria-label={project.archived ? "取消归档项目" : "归档项目"}
						aria-pressed={Boolean(project.archived)}
						onClick={() => void toggleArchived(project)}
					>
						{project.archived ? (
							<ArchiveRestore className="size-3.5" />
						) : (
							<Archive className="size-3.5" />
						)}
					</Button>
					{onBrowseWorkspace ? (
						<Button
							variant="ghost"
							size="sm"
							className="gap-1.5"
							disabled={onlineNodes.length === 0}
							onClick={() => onBrowseWorkspace(project.key)}
						>
							<FolderTree className="size-3.5" /> 文件
						</Button>
					) : null}
					<Button
						size="sm"
						onClick={() => onOpenWorkspace(project.key)}
						disabled={onlineNodes.length === 0}
					>
						打开
					</Button>
				</div>
			</article>
		);
	};

	return (
		<div className="lework-page">
			<PageHeader
				icon={<FolderGit2 className="size-4" />}
				title="项目"
				description="项目一览；每个项目显示所在电脑与 Agent，进入后用会话、Diff、文件与终端处理实际工作。"
				meta={
					<span>
						{projects.length} 个项目 · {onlineCount}/{nodes.length} 个节点在线
					</span>
				}
				actions={
					<Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
						<RefreshCw className={cn("size-3.5", loading && "animate-spin")} /> 刷新
					</Button>
				}
			/>

			<div className="lework-page-body">
				{error ? (
					<p
						role="alert"
						className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive"
					>
						{error}
					</p>
				) : null}

				{projects.length > 0 ? (
					<div className="flex flex-wrap items-center gap-2">
						<Input
							aria-label="搜索项目"
							className="max-w-sm"
							value={query}
							onChange={(event) => setQuery(event.target.value)}
							placeholder="搜索项目名称、路径或最近会话"
						/>
						{(
							[
								["all", "全部"],
								["online", "在线"],
								["offline", "离线"],
							] as const
						).map(([value, label]) => (
							<Button
								key={value}
								size="sm"
								variant={status === value ? "default" : "outline"}
								onClick={() => setStatus(value)}
							>
								{label}
							</Button>
						))}
						<select
							aria-label="筛选节点"
							className="h-8 rounded-lg border border-[var(--lework-border)] bg-transparent px-2 text-sm"
							value={nodeID ?? ""}
							onChange={(event) => setNodeID(event.target.value || null)}
						>
							<option value="">全部节点</option>
							{nodes.map((node) => (
								<option key={node.id} value={node.id}>
									{node.name || node.id}
								</option>
							))}
						</select>
					</div>
				) : null}

				{loading && projects.length === 0 ? (
					<div className="flex items-center gap-2 text-sm text-[var(--lework-text-muted)]">
						<Loader2 className="size-4 animate-spin" /> 正在加载项目…
					</div>
				) : projects.length === 0 ? (
					<div className="lework-empty">
						<span className="lework-empty-icon">
							<CloudOff className="size-7" />
						</span>
						<h2 className="lework-empty-title">还没有项目</h2>
						<p className="lework-empty-description">
							先启动{" "}
							<code className="rounded bg-[var(--lework-surface-soft)] px-1">lework agent</code>
							，并在节点上打开 过至少一个 Git 仓库；Agent 上报后项目会出现在这里。
						</p>
						<Button className="mt-2" variant="outline" onClick={onOpenNodes}>
							<Server className="size-4" /> 管理节点
						</Button>
					</div>
				) : visibleProjects.length === 0 ? (
					<div className="lework-empty">
						<span className="lework-empty-icon">
							<FolderGit2 className="size-7" />
						</span>
						<h2 className="lework-empty-title">没有匹配的项目</h2>
						<p className="lework-empty-description">换个关键词或筛选条件试试。</p>
						{hasFilter ? (
							<Button
								className="mt-2"
								variant="outline"
								onClick={() => {
									setQuery("");
									setStatus("all");
									setNodeID(null);
								}}
							>
								清空筛选
							</Button>
						) : null}
					</div>
				) : (
					<div className="space-y-6">
						{activeProjects.length > 0 ? (
							<div className="grid gap-3 xl:grid-cols-2">{activeProjects.map(renderProject)}</div>
						) : null}
						{archivedProjects.length > 0 ? (
							<section className="space-y-2">
								<h2 className="lework-section-title">已归档 ({archivedProjects.length})</h2>
								<div className="grid gap-3 xl:grid-cols-2">
									{archivedProjects.map(renderProject)}
								</div>
							</section>
						) : null}
					</div>
				)}
			</div>
		</div>
	);
}
