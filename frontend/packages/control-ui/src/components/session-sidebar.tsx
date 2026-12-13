"use client";

import { Button } from "@lework/ui/components/ui/button";
import { cn } from "@lework/ui/lib/utils";
import {
	Archive,
	ArchiveRestore,
	FolderGit2,
	Inbox,
	Loader2,
	Pencil,
	RefreshCw,
} from "lucide-react";
import { type ReactElement, type ReactNode, useState } from "react";
import { engineLabel, sessionEngine } from "../engines";
import { nodeColorStyle, nodeSweepStyle } from "../node-colors";
import { projectDisplayName, type SessionRef, sessionKey } from "../projects/model";
import { sessionStateClass } from "../session-state";
import { buildSidebarGroups, formatRelativeTime } from "../sidebar/model";
import type { NodeView, ProjectSummary, SessionState } from "../types";
import { SessionRenameDialog, type SessionRenameTarget } from "./session-rename-dialog";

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
	/** 判断会话自上次打开后是否有新内容。 */
	unreadOf?: (nodeID: string, sessionID: string, updatedAt: string | undefined) => boolean;
	/** 行标记用的乐观归档状态；缺省时退回 archivedOf。 */
	markedArchivedOf?: (nodeID: string, sessionID: string) => boolean;
	onToggleArchived?: (nodeID: string, sessionID: string) => void;
	onRefresh: () => void;
	/** 嵌入统一侧栏时由外层决定宽度与底色，列表只负责自身内容。 */
	embedded?: boolean;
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
	unreadOf,
	markedArchivedOf,
	onToggleArchived,
	onRefresh,
	embedded = false,
}: SessionSidebarProps): ReactElement {
	const onlineNodeIDs = nodes.filter((node) => node.connected).map((node) => node.id);
	const selectedKey =
		selectedNodeID !== null && selectedSessionID !== null
			? sessionKey(selectedNodeID, selectedSessionID)
			: null;
	const [renameTarget, setRenameTarget] = useState<SessionRenameTarget | null>(null);
	const { groups, ungrouped } = buildSidebarGroups(
		projects,
		sessions,
		onlineNodeIDs,
		stateOf,
		archivedOf,
		selectedKey,
	);
	const visibleGroups = groups.filter((group) => group.total > 0);

	const renderRecent = (recent: SessionRef[]) =>
		recent.map((ref) => {
			const node = nodes.find((item) => item.id === ref.nodeID);
			const rowKey = sessionKey(ref.nodeID, ref.session.id);
			const nodeStyle = nodeColorStyle(node?.color);
			const pending = pendingOf(ref.nodeID, ref.session.id);
			const state = stateOf(ref.nodeID, ref.session.id);
			const stateClass = sessionStateClass(state);
			const archived = (markedArchivedOf ?? archivedOf)?.(ref.nodeID, ref.session.id) ?? false;
			const unread = unreadOf?.(ref.nodeID, ref.session.id, ref.session.updatedAt) ?? false;
			// 分叉来源可能已归档或不在当前快照里，解析不到标题时退回「会话」。
			const forkParent = ref.session.fork
				? sessions.find((item) => item.session.id === ref.session.fork?.sessionID)?.session.title
				: undefined;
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
					style={state === "running" ? nodeSweepStyle(node?.color) : undefined}
				>
					<div className="flex w-full min-w-0 items-start gap-1 px-2">
						<button
							type="button"
							onClick={() => onSelectSession(ref.nodeID, ref.session.id)}
							className="flex min-w-0 flex-1 items-start gap-2 rounded-lg py-1.5 text-left"
						>
							<span className="min-w-0 flex-1">
								<span className="flex min-w-0 items-center gap-1.5">
									<span
										className={cn(
											"truncate text-sm font-medium",
											archived && "text-muted-foreground line-through",
										)}
									>
										{ref.session.title || ref.session.id}
									</span>
									{unread ? (
										<span
											role="img"
											aria-label="未读"
											className="size-1.5 shrink-0 rounded-full bg-[var(--lework-primary)]"
										/>
									) : null}
								</span>
								{ref.session.fork ? (
									<span className="block truncate text-[11px] text-muted-foreground">
										分叉自 {forkParent || "会话"}
									</span>
								) : null}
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
						<Button
							size="icon-xs"
							variant="ghost"
							className="shrink-0"
							aria-label={`重命名会话 ${ref.session.title || ref.session.id}`}
							onClick={() =>
								setRenameTarget({
									nodeID: ref.nodeID,
									sessionID: ref.session.id,
									title: ref.session.title ?? "",
								})
							}
						>
							<Pencil className="size-3.5" />
						</Button>
					</div>
				</div>
			);
		});

	return (
		<aside
			className={cn(
				"flex h-full w-full flex-col overflow-hidden",
				embedded && "lework-sidebar-sessions",
				!embedded && "bg-[var(--lework-sidebar-bg)]/50 md:w-80 md:min-w-80",
			)}
		>
			<div className="flex items-center justify-between gap-2 border-b px-4 py-3">
				<h2 className="text-sm font-semibold tracking-tight">{embedded ? "最近会话" : "会话"}</h2>
				<div className="flex items-center gap-1">
					{onNewTask && !embedded ? (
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
					<p className="px-2 py-3 text-xs text-muted-foreground">
						{embedded ? "还没有会话" : "还没有会话，点「新任务」开始"}
					</p>
				) : null}

				{visibleGroups.map((group) => (
					<section key={group.project.key} className="mt-2.5 first:mt-1">
						<GroupHeading
							label={projectDisplayName(group.project)}
							total={group.total}
							icon={<FolderGit2 className="size-3.5" />}
							onOpen={onOpenProject ? () => onOpenProject(group.project.key) : undefined}
						/>
						<div className="mt-1 space-y-0.5">{renderRecent(group.recent)}</div>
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
					<section className="mt-2.5">
						<GroupHeading
							label="未分组"
							total={ungrouped.total}
							icon={<Inbox className="size-3.5" />}
						/>
						<div className="mt-1 space-y-0.5">{renderRecent(ungrouped.recent)}</div>
					</section>
				) : null}
			</div>

			{renameTarget ? (
				<SessionRenameDialog
					target={renameTarget}
					onClose={() => setRenameTarget(null)}
					onSaved={onRefresh}
				/>
			) : null}
		</aside>
	);
}

/**
 * GroupHeading 用一条淡靛蓝色带标出项目分组。
 *
 * 侧栏不再用分割线切块，分组只靠这条底色带和上下间距区分；总数收进右侧小胶囊，
 * 避免和项目名抢注意力。可点时整条带都是按钮，和下方「查看全部」走同一个回调，
 * 免得用户以为只有文字才点得到。
 */
function GroupHeading({
	label,
	total,
	icon,
	onOpen,
}: {
	label: string;
	total: number;
	icon: ReactNode;
	onOpen?: () => void;
}) {
	const body = (
		<>
			<span className="shrink-0 text-muted-foreground">{icon}</span>
			<span className="min-w-0 flex-1 truncate text-xs font-semibold text-[var(--lework-text-strong)]">
				{label}
			</span>
			<span className="shrink-0 rounded-full bg-background/80 px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-muted-foreground">
				{total}
			</span>
		</>
	);

	if (!onOpen) {
		return (
			<div className="flex items-center gap-1.5 rounded-lg bg-[var(--lework-primary-softer)]/70 px-2 py-1.5">
				{body}
			</div>
		);
	}

	return (
		<button
			type="button"
			onClick={onOpen}
			className="flex w-full items-center gap-1.5 rounded-lg bg-[var(--lework-primary-softer)]/70 px-2 py-1.5 text-left transition-colors hover:bg-[var(--lework-primary-softer)]"
		>
			{body}
		</button>
	);
}
