"use client";

import { Badge } from "@lework/ui/components/ui/badge";
import { Button } from "@lework/ui/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@lework/ui/components/ui/dialog";
import { Input } from "@lework/ui/components/ui/input";
import { cn } from "@lework/ui/lib/utils";
import {
	Check,
	ChevronRight,
	FolderGit2,
	Globe,
	Loader2,
	Pencil,
	Play,
	Plus,
	RefreshCw,
	RotateCcw,
	Search,
	Square,
	TerminalSquare,
	Trash2,
	X,
} from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useControlApi } from "../context";
import { availableEngines, type Engine, engineLabel, sessionEngine } from "../engines";
import { nodeColorStyle } from "../node-colors";
import { sessionStateClass } from "../session-state";
import type { NodeHealth, NodeView, PendingForm, Session, SessionState } from "../types";
import { FormCard } from "./form-card";
import { NodeColorPicker } from "./node-color-picker";

interface NodeSidebarProps {
	nodes: NodeView[];
	selectedNodeID: string | null;
	onSelectNode: (nodeID: string) => void;
	sessions: Session[];
	selectedSessionID: string | null;
	onSelectSession: (sessionID: string) => void;
	onCreateSession: (directory: string, engine?: Engine) => Promise<void>;
	onRefresh: () => void;
	/** 控制台首页的「新建项目」入口；宿主不提供时不渲染按钮。 */
	onCreateProject?: (name: string) => Promise<void>;
	loadingSessions: boolean;
	sessionDirectory: string;
	onFilterSessions: (directory: string) => void;
	onRenameNode: (nodeID: string, name: string) => Promise<void>;
	onSetNodeColor: (nodeID: string, color: string) => Promise<void>;
	onRenameSession: (sessionID: string, title: string) => Promise<void>;
	onDeleteSession: (sessionID: string) => Promise<void>;
	nodeHealth: NodeHealth | null;
	nodeHealthError: string | null;
	lifecycleBusy: "start" | "restart" | "stop" | null;
	onStartOpenCode: () => void | Promise<void>;
	onRestartOpenCode: () => void | Promise<void>;
	onStopOpenCode: () => void | Promise<void>;
	/** 每个会话待处理的审批数量；手机上看不到别的会话，只能靠列表徽标发现。 */
	pendingCounts: Record<string, number>;
	/** 选中节点各会话的执行状态；用来给列表行铺透明渐变跑马灯。 */
	sessionStates: Record<string, SessionState>;
}

function shortTime(value?: string): string {
	if (!value) return "unknown";
	const date = new Date(value);
	if (Number.isNaN(date.getTime())) return "unknown";
	return date.toLocaleString(undefined, {
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
	});
}

function sessionTitle(session: Session): string {
	return session.title || session.id;
}

/** 手机上一屏放不下长路径，只留最后两段作为芯片标签。 */
function shortenedPath(path: string): string {
	const parts = path.split("/").filter(Boolean);
	if (parts.length <= 2) return path;
	return `…/${parts.slice(-2).join("/")}`;
}

export function NodeSidebar({
	nodes,
	selectedNodeID,
	onSelectNode,
	sessions,
	selectedSessionID,
	onSelectSession,
	onCreateSession,
	onRefresh,
	onCreateProject,
	loadingSessions,
	sessionDirectory,
	onFilterSessions,
	onRenameNode,
	onSetNodeColor,
	onRenameSession,
	onDeleteSession,
	nodeHealth,
	nodeHealthError,
	lifecycleBusy,
	onStartOpenCode,
	onRestartOpenCode,
	onStopOpenCode,
	pendingCounts,
	sessionStates,
}: NodeSidebarProps) {
	const [directory, setDirectory] = useState(sessionDirectory);
	const [engine, setEngine] = useState<Engine>("opencode");
	const [creating, setCreating] = useState(false);
	const [createError, setCreateError] = useState<string | null>(null);
	const [filterDraft, setFilterDraft] = useState(sessionDirectory);
	const [renamingNodeID, setRenamingNodeID] = useState<string | null>(null);
	const [nodeNameDraft, setNodeNameDraft] = useState("");
	const [renamingNode, setRenamingNode] = useState(false);
	const [renamingID, setRenamingID] = useState<string | null>(null);
	const [renameDraft, setRenameDraft] = useState("");
	const [renaming, setRenaming] = useState(false);
	const [confirmDeleteID, setConfirmDeleteID] = useState<string | null>(null);
	const [deletingID, setDeletingID] = useState<string | null>(null);
	const [actionError, setActionError] = useState<string | null>(null);
	const [globalOpen, setGlobalOpen] = useState(false);
	const [globalForms, setGlobalForms] = useState<PendingForm[]>([]);
	const [globalLoading, setGlobalLoading] = useState(false);
	const [globalError, setGlobalError] = useState<string | null>(null);
	const [projectOpen, setProjectOpen] = useState(false);
	const [projectName, setProjectName] = useState("");
	const [projectBusy, setProjectBusy] = useState(false);
	const [projectError, setProjectError] = useState<string | null>(null);
	const { client } = useControlApi();
	const selectedNode = nodes.find((node) => node.id === selectedNodeID);
	// 切换节点后原选择可能已不可用，用推导值兜底，避免额外 effect。
	const engines = availableEngines(selectedNode);
	const effectiveEngine = engines.includes(engine) ? engine : "opencode";

	const loadGlobalForms = async () => {
		if (!selectedNodeID) return;
		setGlobalLoading(true);
		setGlobalError(null);
		try {
			setGlobalForms(await client.listNodeForms(selectedNodeID));
		} catch (error) {
			setGlobalForms([]);
			setGlobalError(error instanceof Error ? error.message : "Unable to load global forms");
		} finally {
			setGlobalLoading(false);
		}
	};

	// 入口上的数量在切换节点时就刷新；旧节点失败时静默置空，不打扰会话。
	// biome-ignore lint/correctness/useExhaustiveDependencies: only refetch when the node changes
	useEffect(() => {
		if (!selectedNodeID || !selectedNode?.connected) {
			setGlobalForms([]);
			return;
		}
		void loadGlobalForms();
	}, [selectedNodeID, selectedNode?.connected]);

	useEffect(() => {
		setFilterDraft(sessionDirectory);
		// 工作区详情把目录锁成 workspace 根；新建会话默认落在同一个根，
		// 否则新会话会立刻被过滤器排除、在列表里消失。
		setDirectory(sessionDirectory);
	}, [sessionDirectory]);

	// 手机输入绝对路径很痛苦：把已有会话的工作目录做成快捷芯片。
	const recentDirectories = useMemo(() => {
		const seen = new Set<string>();
		const list: string[] = [];
		for (const session of sessions) {
			const dir = session.directory?.trim();
			if (!dir || seen.has(dir)) continue;
			seen.add(dir);
			list.push(dir);
			if (list.length >= 4) break;
		}
		return list;
	}, [sessions]);

	const pendingTotal = useMemo(
		() => Object.values(pendingCounts).reduce((sum, count) => sum + count, 0),
		[pendingCounts],
	);

	const submitFilter = (event: React.FormEvent) => {
		event.preventDefault();
		onFilterSessions(filterDraft.trim());
	};

	const startNodeRename = (node: NodeView) => {
		setRenamingNodeID(node.id);
		setNodeNameDraft(node.name);
		setActionError(null);
	};

	const submitNodeRename = async (event: React.FormEvent) => {
		event.preventDefault();
		if (!renamingNodeID || renamingNode) return;
		setRenamingNode(true);
		setActionError(null);
		try {
			// 空串会把展示名恢复成 agent 上报的主机名。
			await onRenameNode(renamingNodeID, nodeNameDraft.trim());
			setRenamingNodeID(null);
		} catch (error) {
			setActionError(error instanceof Error ? error.message : "Unable to rename node");
		} finally {
			setRenamingNode(false);
		}
	};

	const applyNodeColor = async (nodeID: string, color: string) => {
		setActionError(null);
		try {
			await onSetNodeColor(nodeID, color);
		} catch (error) {
			setActionError(error instanceof Error ? error.message : "Unable to set node color");
		}
	};

	const startRename = (session: Session) => {
		setRenamingID(session.id);
		setRenameDraft(sessionTitle(session));
		setConfirmDeleteID(null);
		setActionError(null);
	};

	const submitRename = async (event: React.FormEvent) => {
		event.preventDefault();
		const value = renameDraft.trim();
		if (!renamingID || !value || renaming) return;
		setRenaming(true);
		setActionError(null);
		try {
			await onRenameSession(renamingID, value);
			setRenamingID(null);
		} catch (error) {
			setActionError(error instanceof Error ? error.message : "Unable to rename session");
		} finally {
			setRenaming(false);
		}
	};

	const removeSession = async (sessionID: string) => {
		if (deletingID !== null) return;
		setDeletingID(sessionID);
		setActionError(null);
		try {
			await onDeleteSession(sessionID);
			setConfirmDeleteID(null);
		} catch (error) {
			setActionError(error instanceof Error ? error.message : "Unable to delete session");
		} finally {
			setDeletingID(null);
		}
	};

	const submit = async (event: React.FormEvent) => {
		event.preventDefault();
		const value = directory.trim();
		if (!value || creating || !selectedNode?.connected) return;
		setCreating(true);
		setCreateError(null);
		try {
			await onCreateSession(value, effectiveEngine);
			setDirectory("");
		} catch (error) {
			setCreateError(error instanceof Error ? error.message : "Unable to create session");
		} finally {
			setCreating(false);
		}
	};

	const submitProject = async (event: React.FormEvent) => {
		event.preventDefault();
		const value = projectName.trim();
		if (!onCreateProject || !value || projectBusy) return;
		setProjectBusy(true);
		setProjectError(null);
		try {
			await onCreateProject(value);
			setProjectName("");
			setProjectOpen(false);
		} catch (error) {
			setProjectError(error instanceof Error ? error.message : "Unable to create project");
		} finally {
			setProjectBusy(false);
		}
	};

	return (
		<aside className="flex h-full w-full flex-col overflow-hidden border-r bg-muted/25 md:w-80 md:min-w-80">
			<div className="flex items-center gap-3 border-b px-4 pb-4 pt-[max(1rem,env(safe-area-inset-top))] md:pt-4">
				<div className="flex size-9 items-center justify-center rounded-xl bg-primary text-primary-foreground shadow-sm">
					<TerminalSquare className="size-5" />
				</div>
				<div className="min-w-0 flex-1">
					<div className="text-sm font-semibold tracking-tight">Lework</div>
					<div className="text-xs text-muted-foreground">OpenCode control plane</div>
				</div>
				<div className="text-right text-[11px] md:hidden">
					{pendingTotal > 0 ? (
						<div className="font-medium text-amber-600 dark:text-amber-400">
							{pendingTotal} approval{pendingTotal === 1 ? "" : "s"}
						</div>
					) : null}
					<div className="text-muted-foreground">
						{nodes.filter((node) => node.connected).length} online
					</div>
					<div className="text-muted-foreground">{sessions.length} sessions</div>
				</div>
			</div>

			<div className="border-b px-3 py-3">
				<div className="mb-2 flex items-center justify-between px-1">
					<span className="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">
						Nodes
					</span>
					<span className="text-[11px] text-muted-foreground">{nodes.length}</span>
				</div>
				<div className="space-y-1">
					{nodes.length === 0 ? (
						<div className="rounded-lg border border-dashed p-3 text-xs text-muted-foreground">
							No node registered. Start <code className="text-[11px]">lework agent</code>.
						</div>
					) : (
						nodes.map((node) => {
							const nodeStyle = nodeColorStyle(node.color);
							return renamingNodeID === node.id ? (
								<form
									key={node.id}
									onSubmit={submitNodeRename}
									className="flex items-center gap-1 rounded-xl border border-border/70 bg-card p-1.5 shadow-sm md:rounded-lg md:border-transparent"
								>
									<Input
										autoFocus
										value={nodeNameDraft}
										onChange={(event) => setNodeNameDraft(event.target.value)}
										onKeyDown={(event) => {
											if (event.key === "Escape") setRenamingNodeID(null);
										}}
										placeholder="Display name (blank = hostname)"
										className="h-9 min-w-0 flex-1 text-base md:h-7 md:text-xs"
										aria-label="Node display name"
									/>
									<Button
										type="submit"
										size="icon-xs"
										disabled={renamingNode}
										aria-label="Save node display name"
									>
										{renamingNode ? (
											<Loader2 className="size-3.5 animate-spin" />
										) : (
											<Check className="size-3.5" />
										)}
									</Button>
									<Button
										type="button"
										size="icon-xs"
										variant="ghost"
										onClick={() => setRenamingNodeID(null)}
										aria-label="Cancel node rename"
									>
										<X className="size-3.5" />
									</Button>
								</form>
							) : (
								<div
									key={node.id}
									className={cn(
										"relative flex w-full items-center gap-0.5 rounded-xl border border-border/70 bg-card p-1 shadow-sm transition-colors md:rounded-lg md:border-transparent md:shadow-none",
										node.id === selectedNodeID
											? "ring-1 ring-primary/30 md:bg-background md:shadow-sm md:ring-border"
											: "md:bg-transparent md:hover:bg-muted",
									)}
								>
									{nodeStyle && node.id === selectedNodeID ? (
										<span
											aria-hidden
											className={cn(
												"pointer-events-none absolute inset-0 rounded-xl md:rounded-lg",
												nodeStyle.wash,
											)}
										/>
									) : null}
									{nodeStyle ? (
										<span
											aria-hidden
											className={cn(
												"my-1 ml-0.5 w-[3px] shrink-0 self-stretch rounded-full",
												nodeStyle.bar,
											)}
										/>
									) : null}
									<button
										type="button"
										onClick={() => onSelectNode(node.id)}
										className="flex min-w-0 flex-1 items-center gap-3 rounded-lg px-2 py-2 text-left transition-colors active:bg-muted md:gap-2 md:px-1 md:py-1 md:active:bg-transparent"
									>
										<span
											className={cn(
												"size-2 shrink-0 rounded-full",
												node.connected ? "bg-emerald-500" : "bg-muted-foreground/40",
											)}
										/>
										<span className="min-w-0 flex-1">
											<span className="block truncate text-sm font-medium">{node.name}</span>
											<span className="block truncate text-[11px] text-muted-foreground">
												{node.os}/{node.arch} · v{node.agent_version} ·{" "}
												{node.connected ? "online" : "offline"}
											</span>
											<span className="block text-[10px] text-muted-foreground/80">
												seen {shortTime(node.last_seen)}
											</span>
										</span>
									</button>
									<NodeColorPicker
										nodeName={node.name}
										value={node.color}
										onSelect={(color) => applyNodeColor(node.id, color)}
									/>
									<Button
										size="icon-xs"
										variant="ghost"
										onClick={() => startNodeRename(node)}
										aria-label={`Rename ${node.name}`}
									>
										<Pencil className="size-3.5" />
									</Button>
								</div>
							);
						})
					)}
				</div>
			</div>

			{selectedNode ? (
				<div className="border-b px-3 py-3">
					<div className="mb-2 flex items-center justify-between px-1">
						<span className="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">
							OpenCode
						</span>
						<span
							className={cn(
								"rounded-full px-1.5 py-0.5 text-[10px] font-medium",
								nodeHealth?.running
									? "bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300"
									: nodeHealth
										? "bg-muted text-muted-foreground"
										: "bg-amber-100 text-amber-900 dark:bg-amber-950 dark:text-amber-200",
							)}
						>
							{nodeHealth ? (nodeHealth.running ? "running" : "stopped") : "unknown"}
						</span>
					</div>
					<div className="flex gap-1.5">
						<Button
							size="sm"
							variant="outline"
							className="h-8 flex-1 text-xs md:h-7"
							onClick={() => void onStartOpenCode()}
							disabled={
								!selectedNode.connected || lifecycleBusy !== null || nodeHealth?.running === true
							}
						>
							{lifecycleBusy === "start" ? (
								<Loader2 className="size-3.5 animate-spin" />
							) : (
								<Play className="size-3.5" />
							)}
							Start
						</Button>
						<Button
							size="sm"
							variant="outline"
							className="h-8 flex-1 text-xs md:h-7"
							onClick={() => void onRestartOpenCode()}
							disabled={!selectedNode.connected || lifecycleBusy !== null}
						>
							{lifecycleBusy === "restart" ? (
								<Loader2 className="size-3.5 animate-spin" />
							) : (
								<RotateCcw className="size-3.5" />
							)}
							Restart
						</Button>
						<Button
							size="sm"
							variant="outline"
							className="h-8 flex-1 text-xs md:h-7"
							onClick={() => void onStopOpenCode()}
							disabled={
								!selectedNode.connected || lifecycleBusy !== null || nodeHealth?.running === false
							}
						>
							{lifecycleBusy === "stop" ? (
								<Loader2 className="size-3.5 animate-spin" />
							) : (
								<Square className="size-3.5" />
							)}
							Stop
						</Button>
					</div>
					<Button
						variant="outline"
						size="sm"
						className="mt-1.5 h-8 w-full text-xs md:h-7"
						onClick={() => {
							setGlobalOpen(true);
							void loadGlobalForms();
						}}
						disabled={!selectedNode.connected}
					>
						<Globe className="size-3.5" />
						Global forms{globalForms.length > 0 ? ` (${globalForms.length})` : ""}
					</Button>
					{nodeHealth?.base_url ? (
						<p className="mt-1.5 truncate px-1 font-mono text-[10px] text-muted-foreground">
							{nodeHealth.base_url}
						</p>
					) : null}
					{nodeHealthError ? (
						<p className="mt-1.5 px-1 text-[11px] text-destructive">{nodeHealthError}</p>
					) : null}
				</div>
			) : null}

			<div className="flex min-h-0 flex-1 flex-col">
				<div className="flex items-center justify-between px-4 py-3">
					<span className="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">
						Sessions
					</span>
					<div className="flex items-center gap-1">
						{onCreateProject ? (
							<Button
								variant="ghost"
								size="xs"
								onClick={() => {
									setProjectError(null);
									setProjectOpen(true);
								}}
								disabled={!selectedNode?.connected}
							>
								<Plus className="size-3" />
								新建项目
							</Button>
						) : null}
						<Button
							variant="ghost"
							size="icon-xs"
							onClick={onRefresh}
							disabled={!selectedNode || loadingSessions}
							aria-label="Refresh sessions"
						>
							<RefreshCw className={cn("size-3.5", loadingSessions && "animate-spin")} />
						</Button>
					</div>
				</div>

				{selectedNode ? (
					<form onSubmit={submitFilter} className="flex gap-1.5 px-3 pb-2">
						<Input
							value={filterDraft}
							onChange={(event) => setFilterDraft(event.target.value)}
							placeholder="Filter by directory"
							className="h-8 font-mono text-[11px] md:h-7"
							aria-label="Filter sessions by directory"
						/>
						{sessionDirectory ? (
							<Button
								type="button"
								size="icon-xs"
								variant="ghost"
								aria-label="Clear session filter"
								onClick={() => {
									setFilterDraft("");
									onFilterSessions("");
								}}
							>
								<X className="size-3.5" />
							</Button>
						) : null}
						<Button
							type="submit"
							size="icon-xs"
							variant="ghost"
							aria-label="Apply session filter"
							disabled={filterDraft.trim() === sessionDirectory}
						>
							<Search className="size-3.5" />
						</Button>
					</form>
				) : null}

				<div className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
					{!selectedNode ? (
						<p className="px-2 text-xs text-muted-foreground">Select a node to list sessions.</p>
					) : loadingSessions ? (
						<div className="flex items-center gap-2 px-2 py-3 text-xs text-muted-foreground">
							<Loader2 className="size-3.5 animate-spin" /> Loading sessions
						</div>
					) : sessions.length === 0 ? (
						<p className="px-2 text-xs text-muted-foreground">
							No sessions yet. Create one below with an absolute working directory.
						</p>
					) : (
						<div className="space-y-1">
							{sessions.map((session) => {
								const stateClass = sessionStateClass(sessionStates[session.id]);
								const rowEngine = sessionEngine(session);
								return (
									<div
										key={session.id}
										className={cn(
											"rounded-xl border border-border/70 bg-card shadow-sm transition-colors md:rounded-lg md:border-transparent md:bg-transparent md:shadow-none",
											stateClass,
											session.id === selectedSessionID
												? "ring-1 ring-primary/30 md:bg-background md:shadow-sm md:ring-border"
												: "md:hover:bg-muted",
										)}
									>
										{renamingID === session.id ? (
											<form onSubmit={submitRename} className="flex items-center gap-1 p-1.5">
												<Input
													autoFocus
													value={renameDraft}
													onChange={(event) => setRenameDraft(event.target.value)}
													onKeyDown={(event) => {
														if (event.key === "Escape") setRenamingID(null);
													}}
													className="h-8 font-mono text-base md:h-7 md:text-xs"
													aria-label="Session title"
												/>
												<Button
													type="submit"
													size="icon-xs"
													disabled={renaming || !renameDraft.trim()}
													aria-label="Save session title"
												>
													{renaming ? (
														<Loader2 className="size-3.5 animate-spin" />
													) : (
														<Check className="size-3.5" />
													)}
												</Button>
												<Button
													type="button"
													size="icon-xs"
													variant="ghost"
													onClick={() => setRenamingID(null)}
													aria-label="Cancel rename"
												>
													<X className="size-3.5" />
												</Button>
											</form>
										) : (
											<div className="flex items-start gap-1 px-1 py-1">
												<button
													type="button"
													onClick={() => onSelectSession(session.id)}
													className={cn(
														"flex min-w-0 flex-1 items-start gap-3 rounded-md px-2 py-2 text-left transition-colors active:bg-muted md:gap-2 md:px-1 md:py-1",
														// 有状态底色时不叠 hover 背景，免得把跑马灯盖住。
														!stateClass && "md:hover:bg-muted",
													)}
												>
													<FolderGit2 className="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
													<span className="min-w-0 flex-1">
														<span className="block truncate text-sm font-medium">
															{sessionTitle(session)}
														</span>
														<span className="block truncate font-mono text-[10px] text-muted-foreground">
															{session.directory || "default directory"}
														</span>
														<span className="mt-0.5 block text-[10px] text-muted-foreground">
															{shortTime(session.updatedAt)}
														</span>
													</span>
													<Badge
														variant={rowEngine === "codex" ? "outline" : "secondary"}
														className="mt-0.5 h-4 shrink-0 px-1.5 text-[10px]"
													>
														{engineLabel(rowEngine)}
													</Badge>
													{pendingCounts[session.id] ? (
														<span className="mt-0.5 inline-flex shrink-0 items-center gap-1 rounded-full bg-amber-100 px-1.5 py-0.5 text-[10px] font-medium text-amber-900 dark:bg-amber-950/50 dark:text-amber-200">
															<span className="size-1.5 rounded-full bg-amber-500" />
															{pendingCounts[session.id]}
														</span>
													) : null}
													<ChevronRight className="size-4 shrink-0 self-center text-muted-foreground/50 md:hidden" />
												</button>
												<div className="flex shrink-0 items-center gap-0.5 pt-1.5 md:pt-0.5">
													<Button
														size="icon-xs"
														variant="ghost"
														onClick={() => startRename(session)}
														aria-label="Rename session"
													>
														<Pencil className="size-3.5" />
													</Button>
													{confirmDeleteID === session.id ? (
														<>
															<Button
																size="icon-xs"
																variant="destructive"
																onClick={() => void removeSession(session.id)}
																disabled={deletingID !== null}
																aria-label="Confirm delete session"
															>
																{deletingID === session.id ? (
																	<Loader2 className="size-3.5 animate-spin" />
																) : (
																	<Check className="size-3.5" />
																)}
															</Button>
															<Button
																size="icon-xs"
																variant="ghost"
																onClick={() => setConfirmDeleteID(null)}
																aria-label="Cancel delete"
															>
																<X className="size-3.5" />
															</Button>
														</>
													) : (
														<Button
															size="icon-xs"
															variant="ghost"
															onClick={() => {
																setConfirmDeleteID(session.id);
																setRenamingID(null);
															}}
															aria-label="Delete session"
														>
															<Trash2 className="size-3.5" />
														</Button>
													)}
												</div>
											</div>
										)}
									</div>
								);
							})}
						</div>
					)}
				</div>

				{actionError ? (
					<p className="border-t px-3 py-1.5 text-[11px] text-destructive">{actionError}</p>
				) : null}

				<form
					onSubmit={submit}
					className="border-t p-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] md:pb-3"
				>
					<label
						className="mb-1.5 block text-[11px] font-medium text-muted-foreground"
						htmlFor="new-directory"
					>
						New session directory
					</label>
					{recentDirectories.length > 0 ? (
						<div className="-mx-1 mb-2 flex gap-1.5 overflow-x-auto px-1 pb-0.5">
							{recentDirectories.map((dir) => (
								<button
									type="button"
									key={dir}
									onClick={() => setDirectory(dir)}
									title={dir}
									className={cn(
										"shrink-0 rounded-full border px-2.5 py-1 font-mono text-[10px] transition-colors",
										directory === dir
											? "border-primary/40 bg-primary/10 text-foreground"
											: "bg-card text-muted-foreground active:bg-muted",
									)}
								>
									{shortenedPath(dir)}
								</button>
							))}
						</div>
					) : null}
					{engines.length > 1 ? (
						// biome-ignore lint/a11y/useSemanticElements: 引擎芯片是按钮组，不是表单字段集
						<div className="mb-2 flex gap-1.5" role="group" aria-label="Session engine">
							{engines.map((option) => (
								<button
									type="button"
									key={option}
									onClick={() => setEngine(option)}
									aria-pressed={effectiveEngine === option}
									className={cn(
										"shrink-0 rounded-full border px-2.5 py-1 text-[10px] transition-colors",
										effectiveEngine === option
											? "border-primary/40 bg-primary/10 text-foreground"
											: "bg-card text-muted-foreground active:bg-muted",
									)}
								>
									{engineLabel(option)}
								</button>
							))}
						</div>
					) : null}
					<div className="flex gap-1.5">
						<Input
							id="new-directory"
							value={directory}
							onChange={(event) => setDirectory(event.target.value)}
							placeholder="/home/me/project"
							className="h-10 font-mono text-base md:h-8 md:text-xs"
							disabled={!selectedNode?.connected || creating}
						/>
						<Button
							type="submit"
							size="icon"
							className="size-10 shrink-0 md:size-8"
							disabled={!selectedNode?.connected || creating || !directory.trim()}
							aria-label="Create session"
						>
							{creating ? (
								<Loader2 className="size-3.5 animate-spin" />
							) : (
								<Plus className="size-4" />
							)}
						</Button>
					</div>
					{createError ? (
						<p className="mt-1.5 text-[11px] text-destructive">{createError}</p>
					) : null}
					{selectedNode && !selectedNode.connected ? (
						<p className="mt-1.5 text-[11px] text-muted-foreground">Node is offline.</p>
					) : null}
				</form>
			</div>
			<Dialog open={globalOpen} onOpenChange={setGlobalOpen}>
				<DialogContent className="max-h-[80vh] overflow-y-auto sm:max-w-xl">
					<DialogHeader>
						<DialogTitle>Global forms</DialogTitle>
						<DialogDescription>
							Location-level forms are not attached to a session; they disappear once handled.
						</DialogDescription>
					</DialogHeader>
					{globalError ? <p className="text-xs text-destructive">{globalError}</p> : null}
					{globalLoading ? <Loader2 className="size-4 animate-spin" /> : null}
					{globalForms.length === 0 && !globalLoading ? (
						<p className="text-sm text-muted-foreground">No global forms.</p>
					) : null}
					<div className="space-y-3">
						{globalForms.map((form) => (
							<FormCard
								key={form.id}
								form={form}
								onSubmit={async (answer) => {
									if (!selectedNodeID) return;
									await client.replyNodeForm(selectedNodeID, form.id, form.directory ?? "", answer);
									setGlobalForms((current) => current.filter((item) => item.id !== form.id));
								}}
								onCancel={async () => {
									if (!selectedNodeID) return;
									await client.cancelNodeForm(selectedNodeID, form.id, form.directory ?? "");
									setGlobalForms((current) => current.filter((item) => item.id !== form.id));
								}}
							/>
						))}
					</div>
				</DialogContent>
			</Dialog>
			{onCreateProject ? (
				<Dialog open={projectOpen} onOpenChange={setProjectOpen}>
					<DialogContent className="sm:max-w-md">
						<form onSubmit={submitProject}>
							<DialogHeader>
								<DialogTitle>新建项目</DialogTitle>
								<DialogDescription>
									在选中节点的 workspace root 下创建一个空目录。
								</DialogDescription>
							</DialogHeader>
							<Input
								autoFocus
								value={projectName}
								onChange={(event) => setProjectName(event.target.value)}
								placeholder="项目名称"
								className="mt-4"
								aria-label="项目名称"
							/>
							{projectError ? (
								<p className="mt-2 text-[11px] text-destructive">{projectError}</p>
							) : null}
							<DialogFooter className="mt-4">
								<Button
									type="button"
									variant="outline"
									onClick={() => setProjectOpen(false)}
									disabled={projectBusy}
								>
									取消
								</Button>
								<Button type="submit" disabled={projectBusy || !projectName.trim()}>
									{projectBusy ? <Loader2 className="size-3.5 animate-spin" /> : null}
									创建
								</Button>
							</DialogFooter>
						</form>
					</DialogContent>
				</Dialog>
			) : null}
		</aside>
	);
}
