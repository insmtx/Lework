"use client";

import type { PromptSkill } from "@lework/api";
import { Badge } from "@lework/ui/components/ui/badge";
import { Button } from "@lework/ui/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@lework/ui/components/ui/dialog";
import { cn } from "@lework/ui/lib/utils";
import {
	Archive,
	ArchiveRestore,
	ChevronDown,
	Loader2,
	Pencil,
	RefreshCw,
	Trash2,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useCatalog } from "../../catalog/use-catalog";
import { Composer } from "../../components/composer";
import { ModelPicker } from "../../components/model-picker";
import { PageHeader } from "../../components/page-header";
import {
	SessionRenameDialog,
	type SessionRenameTarget,
} from "../../components/session-rename-dialog";
import { useControlApi } from "../../context";
import { availableEngines, type Engine, engineLabel, hasModelSelection } from "../../engines";
import { nodeColorStyle, nodeSweepStyle } from "../../node-colors";
import {
	findProjectForSession,
	projectDisplayName,
	type SessionRef,
	sessionKey,
	sortSessionsByActivity,
} from "../../projects/model";
import { sessionStateClass } from "../../session-state";
import { createSessionAndSend } from "../../sessions/create-and-send";
import { useSessionArchive } from "../../sessions/use-session-archive";
import { useWorkspaceSessions } from "../../sessions/use-workspace-sessions";
import { formatRelativeTime } from "../../sidebar/model";
import type { ModelRef, NodeView, OverviewNode, ProjectSummary, SessionState } from "../../types";
import { resolveProjectNode } from "./project-node";
import { ScheduleSection } from "./schedule-section";

export interface ProjectViewProps {
	projectKey: string;
	onBack: () => void;
	onOpenSession: (nodeID: string, sessionID: string) => void;
	onOpenFiles: () => void;
}

/** newIdempotencyKey 生成首条 prompt 的重试键，成功后轮换避免重复发送。 */
function newIdempotencyKey(): string {
	return typeof crypto !== "undefined" && crypto.randomUUID
		? crypto.randomUUID()
		: `${Date.now()}-${Math.random()}`;
}

/** loadErrorMessage 把单个请求的失败折叠成可展示的一行中文。 */
function loadErrorMessage(reason: unknown, fallback: string): string {
	return reason instanceof Error ? reason.message : fallback;
}

/**
 * ProjectView 是项目概览页：展示项目会话并从主节点继续输入。
 *
 * 会话、diff、权限都以 OpenCode 为准，这里只持有节点索引与输入框；
 * 目标节点与目录由 resolveProjectNode 决定，页面不复制任何执行状态。
 */
export function ProjectView({
	projectKey,
	onBack,
	onOpenSession,
	onOpenFiles,
}: ProjectViewProps): React.ReactElement {
	const { client } = useControlApi();
	const [project, setProject] = useState<ProjectSummary | null>(null);
	const [nodes, setNodes] = useState<NodeView[]>([]);
	const [allProjects, setAllProjects] = useState<ProjectSummary[]>([]);
	const [overview, setOverview] = useState<OverviewNode[]>([]);
	const [sessionNodeID, setSessionNodeID] = useState<string | null>(null);
	const [loading, setLoading] = useState(true);
	const [projectsError, setProjectsError] = useState<string | null>(null);
	const [loadError, setLoadError] = useState<string | null>(null);
	const [engine, setEngine] = useState<Engine>("opencode");
	const [model, setModel] = useState<ModelRef | null>(null);
	const [deleteRef, setDeleteRef] = useState<SessionRef | null>(null);
	const [renameTarget, setRenameTarget] = useState<SessionRenameTarget | null>(null);
	const [rowBusy, setRowBusy] = useState(false);
	const [actionError, setActionError] = useState<string | null>(null);
	const sendKey = useRef(newIdempotencyKey());
	// 切换项目时旧请求可能先返回，用序号丢弃过期结果，避免串到新项目的 canonical。
	const loadSeq = useRef(0);

	const load = useCallback(async () => {
		const seq = ++loadSeq.current;
		setLoading(true);
		// 总览失败只影响状态徽标，不能把整个页面变空。
		const [projectResult, nodeResult, overviewResult] = await Promise.allSettled([
			client.listProjects(),
			client.listNodes(),
			client.getOverview(),
		]);
		if (seq !== loadSeq.current) return;
		const errors: string[] = [];
		if (projectResult.status === "fulfilled") {
			setProjectsError(null);
			setAllProjects(projectResult.value);
			setProject(projectResult.value.find((item) => item.key === projectKey) ?? null);
		} else {
			setProjectsError(loadErrorMessage(projectResult.reason, "无法加载项目"));
		}
		if (nodeResult.status === "fulfilled") {
			setNodes(nodeResult.value);
		} else {
			errors.push(loadErrorMessage(nodeResult.reason, "无法加载电脑"));
		}
		if (overviewResult.status === "fulfilled") {
			setOverview(overviewResult.value);
		} else {
			errors.push(loadErrorMessage(overviewResult.reason, "无法加载会话状态"));
		}
		setLoadError(errors.length > 0 ? errors.join("；") : null);
		setLoading(false);
	}, [client, projectKey]);

	useEffect(() => {
		void load();
	}, [load]);

	// 切换项目后旧的节点筛选不再适用，回到「全部节点」。
	useEffect(() => {
		setSessionNodeID(null);
	}, [projectKey]);

	const resolved = project ? resolveProjectNode(project) : null;
	const targetNode = resolved
		? (nodes.find((node) => node.id === resolved.node.node_id) ?? null)
		: null;
	const engines = availableEngines(targetNode);
	const engineForSend = engines.length > 1 && engines.includes(engine) ? engine : undefined;
	const directory = resolved?.canonical ?? "";
	// 切引擎或目录后旧模型可能不属于新配置；恢复默认。
	useEffect(() => {
		setModel(null);
	}, [engineForSend, resolved?.node.node_id, directory]);
	const { catalog, loading: catalogLoading } = useCatalog(
		client,
		resolved?.node.node_id ?? "",
		resolved?.canonical,
		(engineForSend ?? "opencode") === "opencode",
	);
	const onlineNodeIDs =
		project?.nodes.filter((node) => node.online).map((node) => node.node_id) ?? [];
	const {
		sessions,
		loading: sessionsLoading,
		error: sessionsError,
		refresh,
	} = useWorkspaceSessions(client, onlineNodeIDs);
	const { isArchived, isMarkedArchived, setArchived } = useSessionArchive(client);

	const primaryValue = project
		? project.nodes.some((node) => node.node_id === project.primary_node_id)
			? (project.primary_node_id ?? "")
			: (resolved?.node.node_id ?? "")
		: "";

	const projectSessions = project
		? sortSessionsByActivity(
				sessions.filter(
					(ref) => findProjectForSession(ref.session, allProjects, ref.nodeID)?.key === project.key,
				),
				(ref) => isArchived(ref.nodeID, ref.session.id),
			)
		: [];
	// 节点筛选只影响列表展示；发送目标仍由「主节点」决定。
	const visibleSessions = sessionNodeID
		? projectSessions.filter((ref) => ref.nodeID === sessionNodeID)
		: projectSessions;

	const states: Record<string, Record<string, SessionState>> = {};
	const pending: Record<string, Record<string, number>> = {};
	for (const node of overview) {
		const nodeStates: Record<string, SessionState> = {};
		const nodePending: Record<string, number> = {};
		for (const session of node.sessions) {
			nodeStates[session.session_id] = session.state;
			nodePending[session.session_id] = session.pending_permissions + (session.pending_forms ?? 0);
		}
		states[node.node_id] = nodeStates;
		pending[node.node_id] = nodePending;
	}
	const stateOf = (nodeID: string, sessionID: string) => states[nodeID]?.[sessionID];
	const pendingOf = (nodeID: string, sessionID: string) => pending[nodeID]?.[sessionID] ?? 0;

	const changePrimaryNode = async (nodeID: string) => {
		if (!project) return;
		const previous = project;
		setProject({ ...project, primary_node_id: nodeID });
		setActionError(null);
		try {
			await client.setProjectPrimaryNode(project.key, nodeID);
		} catch (caught) {
			setActionError(caught instanceof Error ? caught.message : "无法切换主节点");
			setProject(previous);
			void load();
		}
	};

	const toggleArchived = async () => {
		if (!project) return;
		const next = !project.archived;
		const previous = project;
		setProject({ ...project, archived: next });
		setAllProjects((current) =>
			current.map((item) => (item.key === project.key ? { ...item, archived: next } : item)),
		);
		setActionError(null);
		try {
			await client.setProjectArchived(project.key, next);
		} catch (caught) {
			setActionError(caught instanceof Error ? caught.message : "无法更新归档状态");
			setProject(previous);
			setAllProjects((current) =>
				current.map((item) =>
					item.key === project.key ? { ...item, archived: previous.archived } : item,
				),
			);
		}
	};

	const send = async (
		text: string,
		files: File[],
		skills?: PromptSkill[],
		commandName?: string,
	) => {
		if (!resolved) throw new Error("没有可用的节点");
		const session = await createSessionAndSend(client, {
			nodeID: resolved.node.node_id,
			directory: resolved.canonical,
			text,
			files,
			idempotencyKey: sendKey.current,
			engine: engineForSend,
			commandName,
			model: model ?? undefined,
			skills,
		});
		sendKey.current = newIdempotencyKey();
		refresh();
		onOpenSession(resolved.node.node_id, session.id);
	};

	const confirmDelete = async () => {
		if (!deleteRef || rowBusy) return;
		setRowBusy(true);
		setActionError(null);
		try {
			await client.deleteSession(deleteRef.nodeID, deleteRef.session.id);
			void setArchived(deleteRef.nodeID, deleteRef.session.id, false);
			setDeleteRef(null);
			refresh();
		} catch (caught) {
			setActionError(caught instanceof Error ? caught.message : "无法删除会话");
		} finally {
			setRowBusy(false);
		}
	};

	if (loading) {
		return (
			<div className="flex h-full items-center justify-center gap-2 bg-[var(--lework-app-bg)] text-sm text-[var(--lework-text-muted)]">
				<Loader2 className="size-4 animate-spin" /> 正在打开项目…
			</div>
		);
	}

	if (projectsError) {
		return (
			<div className="flex h-full flex-col items-center justify-center gap-3 bg-[var(--lework-app-bg)] p-6 text-center">
				<p className="text-sm text-[var(--lework-text-muted)]">{projectsError}</p>
				<Button variant="outline" onClick={onBack}>
					返回项目列表
				</Button>
			</div>
		);
	}

	if (!project) {
		return (
			<div className="flex h-full flex-col items-center justify-center gap-3 bg-[var(--lework-app-bg)] p-6 text-center">
				<p className="text-sm text-[var(--lework-text-muted)]">项目不存在</p>
				<Button variant="outline" onClick={onBack}>
					返回项目列表
				</Button>
			</div>
		);
	}

	return (
		<div className="lework-page">
			<PageHeader
				onBack={onBack}
				backLabel="返回项目列表"
				title={projectDisplayName(project)}
				description={resolved?.canonical ?? project.canonical}
				meta={
					<>
						{project.archived ? <Badge variant="outline">已归档</Badge> : null}
						{project.vcs ? <Badge variant="secondary">{project.vcs}</Badge> : null}
						<span className="lework-chip lework-chip-neutral">
							{onlineNodeIDs.length}/{project.nodes.length} 个节点在线
						</span>
					</>
				}
				actions={
					<>
						<Button
							variant="outline"
							size="sm"
							className="gap-1.5"
							onClick={() => void toggleArchived()}
						>
							{project.archived ? (
								<>
									<ArchiveRestore className="size-3.5" /> 取消归档
								</>
							) : (
								<>
									<Archive className="size-3.5" /> 归档
								</>
							)}
						</Button>
						<Button variant="outline" size="sm" onClick={onOpenFiles}>
							文件
						</Button>
						<Button
							variant="ghost"
							size="icon-sm"
							onClick={() => {
								void load();
								refresh();
							}}
							aria-label="刷新会话"
						>
							<RefreshCw className="size-3.5" />
						</Button>
					</>
				}
			/>

			<div className="lework-page-body">
				{loadError ? (
					<p
						role="alert"
						className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
					>
						{loadError}
					</p>
				) : null}
				{actionError ? (
					<p
						role="alert"
						className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
					>
						{actionError}
					</p>
				) : null}

				<section className="lework-card space-y-3 p-4 md:p-5">
					<div className="flex flex-wrap items-center gap-2 lework-text-caption">
						<label className="flex items-center gap-2">
							<span>主节点</span>
							<span className="lework-select-wrap">
								<select
									aria-label="主节点"
									className="lework-select max-w-40"
									value={primaryValue}
									onChange={(event) => void changePrimaryNode(event.target.value)}
								>
									{project.nodes.map((node) => (
										<option key={node.node_id} value={node.node_id}>
											{nodes.find((item) => item.id === node.node_id)?.name ?? node.node_id}
										</option>
									))}
								</select>
								<ChevronDown aria-hidden />
							</span>
						</label>
						<div className="ml-auto flex items-center gap-2">
							{engines.length > 1 ? (
								<div className="flex items-center gap-1">
									{engines.map((option) => (
										<Button
											key={option}
											type="button"
											size="sm"
											variant={engine === option ? "default" : "ghost"}
											onClick={() => setEngine(option)}
										>
											{engineLabel(option)}
										</Button>
									))}
								</div>
							) : null}
							{hasModelSelection(targetNode) && resolved && directory ? (
								<ModelPicker
									nodeID={resolved.node.node_id}
									engine={engineForSend ?? "opencode"}
									directory={directory}
									value={model}
									onSelect={(option) => setModel({ providerID: option.providerID, id: option.id })}
								/>
							) : null}
						</div>
					</div>
					<Composer
						onSend={send}
						onSendCommand={(name, text, files) => send(text, files, undefined, name)}
						catalog={catalog}
						catalogLoading={catalogLoading}
						nodeConnected={resolved?.online ?? false}
						disabledReason={resolved?.online ? undefined : "节点离线，无法继续"}
						placeholder="描述你想让它完成的任务…"
						sendLabel="发送任务"
						textareaLabel="任务内容"
					/>
				</section>

				<ScheduleSection
					projectKey={project.key}
					online={resolved?.online ?? false}
					archived={Boolean(project.archived)}
					onOpenSession={onOpenSession}
				/>

				<section className="space-y-3">
					<div className="flex flex-wrap items-center justify-between gap-2">
						<h2 className="lework-section-title">会话</h2>
						{project.nodes.length > 1 ? (
							<label className="flex items-center gap-2 lework-text-caption">
								<span>节点</span>
								<span className="lework-select-wrap">
									<select
										aria-label="按节点筛选会话"
										className="lework-select max-w-40"
										value={sessionNodeID ?? ""}
										onChange={(event) => setSessionNodeID(event.target.value || null)}
									>
										<option value="">全部节点</option>
										{project.nodes.map((node) => (
											<option key={node.node_id} value={node.node_id}>
												{nodes.find((item) => item.id === node.node_id)?.name ?? node.node_id}
											</option>
										))}
									</select>
									<ChevronDown aria-hidden />
								</span>
							</label>
						) : null}
					</div>
					{sessionsLoading ? (
						<p className="text-xs text-[var(--lework-text-subtle)]">正在加载会话…</p>
					) : sessionsError ? (
						<p
							role="alert"
							className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
						>
							{sessionsError}
						</p>
					) : visibleSessions.length === 0 ? (
						<p className="text-xs text-[var(--lework-text-subtle)]">
							{sessionNodeID ? "该节点还没有会话" : "还没有会话"}
						</p>
					) : (
						<div className="lework-card overflow-hidden">
							{visibleSessions.map((ref) => {
								const rowNode = nodes.find((node) => node.id === ref.nodeID);
								const dot = nodeColorStyle(rowNode?.color)?.dot;
								const pendingCount = pendingOf(ref.nodeID, ref.session.id);
								const archived = isMarkedArchived(ref.nodeID, ref.session.id);
								return (
									<div
										key={sessionKey(ref.nodeID, ref.session.id)}
										className={cn(
											"group flex items-center gap-2 border-b px-3 py-2 last:border-b-0 transition-colors hover:bg-[var(--lework-surface-soft)]",
											sessionStateClass(stateOf(ref.nodeID, ref.session.id)),
										)}
										style={
											stateOf(ref.nodeID, ref.session.id) === "running"
												? nodeSweepStyle(rowNode?.color)
												: undefined
										}
									>
										<button
											type="button"
											onClick={() => onOpenSession(ref.nodeID, ref.session.id)}
											className="flex min-w-0 flex-1 items-center gap-3 rounded-md py-1 text-left"
										>
											<span
												className={cn(
													"min-w-0 flex-1 truncate text-sm font-medium",
													archived && "text-muted-foreground line-through",
												)}
											>
												{ref.session.title?.trim() || "未命名会话"}
											</span>
											<span className="flex shrink-0 items-center gap-1.5 lework-text-caption">
												<span className={cn("size-1.5 shrink-0 rounded-full bg-muted", dot)} />
												<span className="max-w-28 truncate">{rowNode?.name ?? ref.nodeID}</span>
											</span>
											<span className="shrink-0 lework-text-caption">
												{formatRelativeTime(ref.session.updatedAt)}
											</span>
										</button>
										{pendingCount > 0 ? (
											<span className="lework-chip lework-chip-warn shrink-0">
												{pendingCount} 待处理
											</span>
										) : null}
										<div className="flex shrink-0 items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100">
											<Button
												size="icon-xs"
												variant="ghost"
												aria-label={archived ? "取消归档" : "归档会话"}
												aria-pressed={archived}
												onClick={() => {
													void setArchived(ref.nodeID, ref.session.id, !archived);
												}}
											>
												{archived ? (
													<ArchiveRestore className="size-3.5" />
												) : (
													<Archive className="size-3.5" />
												)}
											</Button>
											<Button
												size="icon-xs"
												variant="ghost"
												aria-label="重命名会话"
												onClick={() => {
													setActionError(null);
													setRenameTarget({
														nodeID: ref.nodeID,
														sessionID: ref.session.id,
														title: ref.session.title ?? "",
													});
												}}
											>
												<Pencil className="size-3.5" />
											</Button>
											<Button
												size="icon-xs"
												variant="ghost"
												aria-label="删除会话"
												onClick={() => {
													setActionError(null);
													setDeleteRef(ref);
												}}
											>
												<Trash2 className="size-3.5" />
											</Button>
										</div>
									</div>
								);
							})}
						</div>
					)}
				</section>
			</div>

			{renameTarget ? (
				<SessionRenameDialog
					target={renameTarget}
					onClose={() => setRenameTarget(null)}
					onSaved={refresh}
				/>
			) : null}

			<Dialog
				open={deleteRef !== null}
				onOpenChange={(open) => {
					if (!open) setDeleteRef(null);
				}}
			>
				<DialogContent className="max-w-sm">
					<DialogHeader>
						<DialogTitle>删除会话</DialogTitle>
					</DialogHeader>
					<p className="text-xs text-[var(--lework-text-muted)]">
						删除后无法恢复，确定删除「
						{deleteRef?.session.title?.trim() || "未命名会话"}
						」？
					</p>
					<DialogFooter>
						<Button
							type="button"
							variant="outline"
							onClick={() => setDeleteRef(null)}
							disabled={rowBusy}
						>
							取消
						</Button>
						<Button
							type="button"
							variant="destructive"
							onClick={() => void confirmDelete()}
							disabled={rowBusy}
						>
							删除
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}
