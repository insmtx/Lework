"use client";

import { Button } from "@lework/ui/components/ui/button";
import { cn } from "@lework/ui/lib/utils";
import { Archive, ArchiveRestore, Loader2, RefreshCw } from "lucide-react";
import type { ReactElement } from "react";
import { engineLabel, sessionEngine } from "../engines";
import { nodeColorStyle } from "../node-colors";
import { projectDisplayName, type SessionRef, sessionKey } from "../projects/model";
import { sessionStateClass } from "../session-state";
import { buildSidebarGroups, formatRelativeTime } from "../sidebar/model";
import type { NodeView, ProjectSummary, SessionState } from "../types";

export interface SessionSidebarProps {
	projects: ProjectSummary[];
	sessions: SessionRef[];
	nodes: NodeView[];
	selectedNodeID: string | null;
	selectedSessionID: string | null;
	onSelectSession: (nodeID: string, sessionID: string) => void;
	onNewTask?: () => void;
	onOpenProject?: (projectKey: string) => void;
	loading: boolean;
	error: string | null;
	stateOf: (nodeID: string, sessionID: string) => SessionState | undefined;
	pendingOf: (nodeID: string, sessionID: string) => number;
	archivedOf?: (nodeID: string, sessionID: string) => boolean;
	/** 行标记用的乐观归档状态；缺省时退回 archivedOf。 */
	markedArchivedOf?: (nodeID: string, sessionID: string) => boolean;
	onToggleArchived?: (nodeID: string, sessionID: string) => void;
	onRefresh: () => void;
}

/**
 * SessionSidebar 按项目聚合最近会话，是控制面唯一的会话入口。
 *
 * 会话身份是「节点 + 会话 id」：同名会话会同时出现在不同节点上，只按 id
 * 选中会把用户带到错误的机器。项目只露出最近几条，完整列表交给项目页。
 */
export function SessionSidebar({
	projects,
	sessions,
	nodes,
	selectedNodeID,
	selectedSessionID,
	onSelectSession,
	onNewTask,
	onOpenProject,
	loading,
	error,
	stateOf,
	pendingOf,
	archivedOf,
	markedArchivedOf,
	onToggleArchived,
	onRefresh,
}: SessionSidebarProps): ReactElement {
	const onlineNodeIDs = nodes.filter((node) => node.connected).map((node) => node.id);
	const { groups, ungrouped } = buildSidebarGroups(
		projects,
		sessions,
		onlineNodeIDs,
		stateOf,
		archivedOf,
	);
	const visibleGroups = groups.filter((group) => group.total > 0);

	const selectedKey =
		selectedNodeID !== null && selectedSessionID !== null
			? sessionKey(selectedNodeID, selectedSessionID)
			: null;

	const renderRecent = (recent: SessionRef[]) =>
		recent.map((ref) => {
			const node = nodes.find((item) => item.id === ref.nodeID);
			const rowKey = sessionKey(ref.nodeID, ref.session.id);
			const nodeStyle = nodeColorStyle(node?.color);
			const pending = pendingOf(ref.nodeID, ref.session.id);
			const stateClass = sessionStateClass(stateOf(ref.nodeID, ref.session.id));
			const archived = (markedArchivedOf ?? archivedOf)?.(ref.nodeID, ref.session.id) ?? false;
			return (
				<div
					key={rowKey}
					className={cn(
						"rounded-lg border border-transparent transition-colors",
						stateClass,
						rowKey === selectedKey
							? "bg-background shadow-sm ring-1 ring-border"
							: "hover:bg-muted",
					)}
				>
					<div className="flex w-full min-w-0 items-start gap-1 px-2">
						<button
							type="button"
							onClick={() => onSelectSession(ref.nodeID, ref.session.id)}
							className="flex min-w-0 flex-1 items-start gap-2 rounded-lg py-1.5 text-left"
						>
							<span className="min-w-0 flex-1">
								<span
									className={cn(
										"block truncate text-sm font-medium",
										archived && "text-muted-foreground line-through",
									)}
								>
									{ref.session.title || ref.session.id}
								</span>
								<span className="mt-0.5 flex items-center gap-1.5 text-[11px] text-muted-foreground">
									<span
										className={cn(
											"size-2 shrink-0 rounded-full",
											nodeStyle ? nodeStyle.dot : "bg-muted-foreground/40",
										)}
									/>
									<span className="truncate">{node?.name ?? ref.nodeID}</span>
									<span aria-hidden>·</span>
									<span className="shrink-0">{engineLabel(sessionEngine(ref.session))}</span>
									<span aria-hidden>·</span>
									<span className="shrink-0">{formatRelativeTime(ref.session.updatedAt)}</span>
								</span>
							</span>
							{pending > 0 ? (
								<span className="mt-0.5 inline-flex shrink-0 items-center gap-1 rounded-full bg-[var(--lework-warning-soft)] px-1.5 py-0.5 text-[11px] font-medium text-[var(--lework-warning)]">
									<span className="size-1.5 rounded-full bg-[var(--lework-warning)]" />
									{pending}
								</span>
							) : null}
						</button>
						{onToggleArchived ? (
							<Button
								size="icon-xs"
								variant="ghost"
								className="shrink-0"
								aria-label={archived ? "取消归档" : "归档会话"}
								aria-pressed={archived}
								onClick={() => onToggleArchived(ref.nodeID, ref.session.id)}
							>
								{archived ? (
									<ArchiveRestore className="size-3.5" />
								) : (
									<Archive className="size-3.5" />
								)}
							</Button>
						) : null}
					</div>
				</div>
			);
		});

	return (
		<aside className="flex h-full w-full flex-col overflow-hidden border-r bg-muted/25 md:w-80 md:min-w-80">
			<div className="flex items-center justify-between gap-2 border-b px-4 py-3">
				<h2 className="text-sm font-semibold tracking-tight">会话</h2>
				<div className="flex items-center gap-1">
					{onNewTask ? (
						<Button variant="ghost" size="xs" onClick={onNewTask}>
							＋ 新任务
						</Button>
					) : null}
					<Button variant="ghost" size="icon-xs" onClick={onRefresh} aria-label="刷新会话">
						{loading ? (
							<Loader2 className="size-3.5 animate-spin" />
						) : (
							<RefreshCw className="size-3.5" />
						)}
					</Button>
				</div>
			</div>

			{error ? <p className="px-3 py-1.5 text-[11px] text-destructive">{error}</p> : null}

			<div className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
				{visibleGroups.length === 0 && !ungrouped ? (
					<p className="px-2 py-3 text-xs text-muted-foreground">还没有会话，点「新任务」开始</p>
				) : null}

				{visibleGroups.map((group) => (
					<section key={group.project.key}>
						<div className="flex items-center justify-between gap-2 px-2 pb-1 pt-3">
							{onOpenProject ? (
								<button
									type="button"
									onClick={() => onOpenProject(group.project.key)}
									className="min-w-0 truncate text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
								>
									{projectDisplayName(group.project)}
								</button>
							) : (
								<span className="min-w-0 truncate text-xs font-medium text-muted-foreground">
									{projectDisplayName(group.project)}
								</span>
							)}
							<span className="shrink-0 text-[11px] text-muted-foreground">{group.total}</span>
						</div>
						<div className="space-y-1">{renderRecent(group.recent)}</div>
						{onOpenProject && group.total > group.recent.length ? (
							<Button
								variant="ghost"
								size="xs"
								className="mt-1 w-full justify-start text-xs text-muted-foreground"
								onClick={() => onOpenProject(group.project.key)}
							>
								查看全部
							</Button>
						) : null}
					</section>
				))}

				{ungrouped ? (
					<section>
						<div className="flex items-center justify-between gap-2 px-2 pb-1 pt-3">
							<span className="text-xs font-medium text-muted-foreground">未分组</span>
							<span className="shrink-0 text-[11px] text-muted-foreground">{ungrouped.total}</span>
						</div>
						<div className="space-y-1">{renderRecent(ungrouped.recent)}</div>
					</section>
				) : null}
			</div>
		</aside>
	);
}
