"use client";

import type { PromptSkill } from "@lework/api";
import { Button } from "@lework/ui/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@lework/ui/components/ui/dialog";
import { Input } from "@lework/ui/components/ui/input";
import { cn } from "@lework/ui/lib/utils";
import { Archive, ArchiveRestore, ChevronDown, MessageSquare } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { useCatalog } from "../../catalog/use-catalog";
import { Composer } from "../../components/composer";
import { ModelPicker } from "../../components/model-picker";
import { PageHeader } from "../../components/page-header";
import { useControlApi } from "../../context";
import { availableEngines, type Engine, engineLabel, hasModelSelection } from "../../engines";
import { nodeColorStyle, nodeSweepStyle } from "../../node-colors";
import {
	findProjectForSession,
	nodeCanCreateSession,
	projectDirectoryOnNode,
	projectDisplayName,
	projectNameError,
	projectsOnNode,
	resolveDefaultProject,
	sessionKey,
	sortSessionsByActivity,
} from "../../projects/model";
import { sessionStateClass } from "../../session-state";
import { createSessionAndSend } from "../../sessions/create-and-send";
import { useSessionArchive } from "../../sessions/use-session-archive";
import { useWorkspaceSessions } from "../../sessions/use-workspace-sessions";
import { formatRelativeTime } from "../../sidebar/model";
import type { ModelRef, NodeView, OverviewNode, ProjectSummary, SessionState } from "../../types";
import { homeStats } from "./home-stats";
import { readNewTaskTarget, writeNewTaskTarget } from "./new-task-target";

export interface NewTaskViewProps {
	onOpenSession: (nodeID: string, sessionID: string) => void;
}

/** DEFAULT_PROJECT_PREFERENCE 是「进入新任务页时定位的项目」，存控制面账号偏好。 */
const DEFAULT_PROJECT_PREFERENCE = "newtask.project";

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
 * NewTaskView 是任务优先的首页：选一台电脑与目录，写下任务就发送。
 *
 * 项目只是目录选择的一种快捷方式，页面不持有任何会话状态；默认目录会升级到
 * 其所在的最深项目，避免任务落到项目外后在项目列表里消失。
 */
export function NewTaskView({ onOpenSession }: NewTaskViewProps): React.ReactElement {
	const { client } = useControlApi();
	const { isArchived, isMarkedArchived, setArchived } = useSessionArchive(client);
	const [nodes, setNodes] = useState<NodeView[]>([]);
	const [projects, setProjects] = useState<ProjectSummary[]>([]);
	const [overview, setOverview] = useState<OverviewNode[]>([]);
	const [loading, setLoading] = useState(true);
	const [loadError, setLoadError] = useState<string | null>(null);
	// 单次总览请求失败时对应指标未知，显示 — 而不是假 0。
	const [statsFailed, setStatsFailed] = useState({
		nodes: false,
		projects: false,
		overview: false,
	});
	const [selectedNodeID, setSelectedNodeID] = useState<string | null>(null);
	// projectKey 为空串表示「我的目录」；"__new__" 表示新建项目弹窗。
	const [projectKey, setProjectKey] = useState("");
	const [defaultProjectKey, setDefaultProjectKey] = useState("");
	const [savingDefault, setSavingDefault] = useState(false);
	const [defaultError, setDefaultError] = useState<string | null>(null);
	const [pendingProject, setPendingProject] = useState<{
		name: string;
		directory: string;
	} | null>(null);
	const [engine, setEngine] = useState<Engine>("opencode");
	const [model, setModel] = useState<ModelRef | null>(null);
	const [draftName, setDraftName] = useState("");
	const [creating, setCreating] = useState(false);
	const [createError, setCreateError] = useState<string | null>(null);
	const sendKey = useRef(newIdempotencyKey());

	useEffect(() => {
		let cancelled = false;
		Promise.allSettled([
			client.listNodes(),
			client.listProjects(),
			client.getOverview(),
			client.getPreferences(),
		])
			.then(([nodeResult, projectResult, overviewResult, prefResult]) => {
				if (cancelled) return;
				const errors: string[] = [];
				const failed = { nodes: false, projects: false, overview: false };
				let nodeList: NodeView[] = [];
				let projectList: ProjectSummary[] = [];
				let preferences: Record<string, string> = {};
				if (nodeResult.status === "fulfilled") {
					nodeList = nodeResult.value;
					setNodes(nodeList);
				} else {
					failed.nodes = true;
					errors.push(loadErrorMessage(nodeResult.reason, "无法加载电脑"));
				}
				if (projectResult.status === "fulfilled") {
					projectList = projectResult.value;
					setProjects(projectList);
				} else {
					failed.projects = true;
					errors.push(loadErrorMessage(projectResult.reason, "无法加载项目"));
				}
				if (overviewResult.status === "fulfilled") {
					setOverview(overviewResult.value);
				} else {
					failed.overview = true;
					errors.push(loadErrorMessage(overviewResult.reason, "无法加载会话状态"));
				}
				if (prefResult.status === "fulfilled") {
					preferences = prefResult.value;
					setDefaultProjectKey(preferences[DEFAULT_PROJECT_PREFERENCE] ?? "");
				} else {
					errors.push(loadErrorMessage(prefResult.reason, "无法加载默认项目"));
				}

				// 恢复本机上次选择：节点仍可建会话才用；项目失效时回落到默认项目。
				const stored = readNewTaskTarget();
				const storedNode =
					stored &&
					nodeList.find(
						(node) => node.id === stored.nodeID && node.connected && nodeCanCreateSession(node),
					);
				const creatable = nodeList.find((node) => node.connected && nodeCanCreateSession(node));
				const connected = nodeList.find((node) => node.connected);
				const chosenNode = storedNode ?? creatable ?? connected ?? nodeList[0] ?? null;
				setSelectedNodeID(chosenNode?.id ?? null);

				const defaultKey = preferences[DEFAULT_PROJECT_PREFERENCE] ?? "";
				const candidateProjects = chosenNode ? projectsOnNode(projectList, chosenNode.id) : [];
				const storedProjectKey = storedNode ? (stored?.projectKey ?? "") : "";
				if (
					storedProjectKey &&
					candidateProjects.some((project) => project.key === storedProjectKey)
				) {
					setProjectKey(storedProjectKey);
				} else if (defaultKey && candidateProjects.some((project) => project.key === defaultKey)) {
					setProjectKey(defaultKey);
				} else {
					setProjectKey("");
				}

				setStatsFailed(failed);
				setLoadError(errors.length > 0 ? errors.join("；") : null);
			})
			.finally(() => {
				if (!cancelled) setLoading(false);
			});
		return () => {
			cancelled = true;
		};
	}, [client]);

	const selectedNode = nodes.find((node) => node.id === selectedNodeID) ?? null;
	const root = selectedNode?.workspace_roots?.[0] ?? "";
	const nodeProjects = selectedNodeID ? projectsOnNode(projects, selectedNodeID) : [];
	const selectedProject =
		projectKey && projectKey !== "__new__"
			? (nodeProjects.find((project) => project.key === projectKey) ?? null)
			: null;

	// 目录优先级：刚创建的项目 > 选中的项目 > 我的目录（升级到最深项目）。
	let directory = "";
	if (pendingProject) {
		directory = pendingProject.directory;
	} else if (selectedProject && selectedNodeID) {
		directory = projectDirectoryOnNode(selectedProject, selectedNodeID);
	} else if (selectedNodeID && root) {
		const fallback = resolveDefaultProject(projects, selectedNodeID, root);
		directory = fallback ? projectDirectoryOnNode(fallback, selectedNodeID) : root;
	}

	const engines = availableEngines(selectedNode);
	const engineForSend = engines.length > 1 && engines.includes(engine) ? engine : undefined;
	// 切引擎或目录后旧模型可能不属于新配置；恢复默认。
	useEffect(() => {
		setModel(null);
	}, [engineForSend, selectedNodeID, directory]);
	const { catalog, loading: catalogLoading } = useCatalog(
		client,
		selectedNodeID ?? "",
		directory || undefined,
		(engineForSend ?? "opencode") === "opencode",
	);
	const usableNode = Boolean(selectedNode?.connected && nodeCanCreateSession(selectedNode));
	const hasUsableNode = nodes.some((node) => node.connected && nodeCanCreateSession(node));
	const canSend = usableNode && Boolean(directory);
	const disabledReason = !usableNode
		? "这台电脑当前不可用"
		: !directory
			? "这台电脑没有可写的工作目录"
			: undefined;
	const projectSelectValue = pendingProject ? "__pending__" : projectKey;
	const stats = useMemo(() => homeStats(nodes, projects, overview), [nodes, projects, overview]);
	const statsUnavailable = statsFailed.nodes || statsFailed.projects || statsFailed.overview;
	const statValue = (value: string | number, unknown: boolean) =>
		loading || unknown ? "—" : value;

	// 新建项目登记到列表后切回真实项目，避免下拉里出现两个同名选项。
	useEffect(() => {
		if (!pendingProject || !selectedNodeID) return;
		const match = projects.find(
			(project) =>
				project.nodes.some((node) => node.node_id === selectedNodeID) &&
				projectDirectoryOnNode(project, selectedNodeID) === pendingProject.directory,
		);
		if (!match) return;
		setProjectKey(match.key);
		writeNewTaskTarget({ nodeID: selectedNodeID, projectKey: match.key });
		setPendingProject(null);
	}, [pendingProject, projects, selectedNodeID]);

	const onlineNodeIDs = nodes.filter((node) => node.connected).map((node) => node.id);
	const { sessions } = useWorkspaceSessions(client, onlineNodeIDs);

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

	const [recentLimit, setRecentLimit] = useState(8);
	const sortedRecent = sortSessionsByActivity(sessions, (ref) =>
		isArchived(ref.nodeID, ref.session.id),
	);
	const recent = sortedRecent.slice(0, recentLimit);
	const hasMoreRecent = recent.length < sortedRecent.length;
	const loadMoreRecent = () => setRecentLimit((limit) => limit + 8);
	const nameError = projectNameError(draftName);

	const changeNode = (nodeID: string) => {
		setSelectedNodeID(nodeID);
		setEngine("opencode");
		setPendingProject(null);
		const stillOnNode = projectsOnNode(projects, nodeID).some(
			(project) => project.key === projectKey,
		);
		const nextProjectKey = stillOnNode ? projectKey : "";
		if (!stillOnNode) setProjectKey("");
		writeNewTaskTarget({ nodeID, projectKey: nextProjectKey });
	};

	const closeNewProject = () => {
		setProjectKey("");
		setDraftName("");
		setCreateError(null);
	};

	const isDefaultProject = Boolean(selectedProject && selectedProject.key === defaultProjectKey);
	const setAsDefault = async () => {
		if (!selectedProject || savingDefault) return;
		setSavingDefault(true);
		setDefaultError(null);
		try {
			await client.setPreference(DEFAULT_PROJECT_PREFERENCE, selectedProject.key);
			setDefaultProjectKey(selectedProject.key);
		} catch (caught) {
			setDefaultError(loadErrorMessage(caught, "无法设为默认项目"));
		} finally {
			setSavingDefault(false);
		}
	};

	const createProject = async () => {
		if (!selectedNodeID || nameError || creating) return;
		setCreating(true);
		setCreateError(null);
		try {
			const result = await client.createProject(selectedNodeID, draftName.trim());
			setPendingProject({ name: draftName.trim(), directory: result.canonical });
			setProjectKey("");
			// 待建项目还没有聚合键，先记住电脑，下次至少回到同一台机器。
			writeNewTaskTarget({ nodeID: selectedNodeID, projectKey: "" });
			setDraftName("");
			// 项目在 agent 侧登记后才能从列表读到；刷新失败不影响本次发送。
			void client
				.listProjects()
				.then(setProjects)
				.catch(() => undefined);
		} catch (caught) {
			setCreateError(caught instanceof Error ? caught.message : "无法创建项目");
		} finally {
			setCreating(false);
		}
	};

	const send = async (
		text: string,
		files: File[],
		skills?: PromptSkill[],
		commandName?: string,
	) => {
		if (!selectedNodeID || !directory) throw new Error("这台电脑没有可写的工作目录");
		const session = await createSessionAndSend(client, {
			nodeID: selectedNodeID,
			directory,
			text,
			files,
			idempotencyKey: sendKey.current,
			engine: engineForSend,
			commandName,
			model: model ?? undefined,
			skills,
		});
		sendKey.current = newIdempotencyKey();
		setPendingProject(null);
		onOpenSession(selectedNodeID, session.id);
	};

	return (
		<div
			className="lework-page"
			onScroll={(event) => {
				const el = event.currentTarget;
				if (el.scrollHeight - el.scrollTop - el.clientHeight > 120) return;
				if (recent.length < sortedRecent.length) loadMoreRecent();
			}}
		>
			<PageHeader
				icon={<MessageSquare className="size-4" />}
				title="新任务"
				description="选一台电脑和目录，把任务交给 Agent。"
				meta={
					<span>
						{loading
							? "正在读取节点与项目…"
							: statsUnavailable
								? "部分数据暂不可用"
								: `${stats.online}/${stats.totalNodes} 台电脑在线 · ${stats.pending} 条待处理`}
					</span>
				}
			/>
			<div className="lework-page-body">
				<section className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
					<div className="lework-stat">
						<span className="lework-stat-label">在线电脑</span>
						<span className="lework-stat-value">
							{statValue(`${stats.online}/${stats.totalNodes}`, statsFailed.nodes)}
						</span>
						<span className="lework-stat-hint">节点主动出站，无需开放端口</span>
					</div>
					<div className="lework-stat">
						<span className="lework-stat-label">项目</span>
						<span className="lework-stat-value">
							{statValue(stats.projects, statsFailed.projects)}
						</span>
						<span className="lework-stat-hint">Agent 上报的项目</span>
					</div>
					<div className="lework-stat">
						<span className="lework-stat-label">待处理</span>
						<span className="lework-stat-value">
							{statValue(stats.pending, statsFailed.overview)}
						</span>
						<span className="lework-stat-hint">来自进行中的会话</span>
					</div>
					<div className="lework-stat">
						<span className="lework-stat-label">运行中</span>
						<span className="lework-stat-value">
							{statValue(stats.running, statsFailed.overview)}
						</span>
						<span className="lework-stat-hint">正在执行的会话</span>
					</div>
				</section>

				{loadError ? (
					<p
						role="alert"
						className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
					>
						{loadError}
					</p>
				) : null}

				{!loading && !hasUsableNode ? (
					<p className="rounded-lg border bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
						没有可用的电脑，先在「我的电脑」里添加节点
					</p>
				) : null}

				<section className="lework-card space-y-3 p-4 md:p-5">
					<div className="flex flex-wrap items-center gap-2 lework-text-caption">
						<label className="flex items-center gap-2">
							<span>电脑</span>
							<span
								className={cn(
									"size-2 rounded-full",
									nodeColorStyle(selectedNode?.color)?.dot ?? "bg-[var(--lework-text-subtle)]",
								)}
							/>
							<span className="lework-select-wrap">
								<select
									aria-label="选择电脑"
									className="lework-select max-w-40"
									value={selectedNodeID ?? ""}
									onChange={(event) => changeNode(event.target.value)}
								>
									{nodes.map((node) => (
										<option
											key={node.id}
											value={node.id}
											disabled={!node.connected || !nodeCanCreateSession(node)}
										>
											{node.name}
										</option>
									))}
								</select>
								<ChevronDown aria-hidden />
							</span>
						</label>

						<label className="flex items-center gap-2">
							<span>项目</span>
							<span className="lework-select-wrap">
								<select
									aria-label="选择项目"
									className="lework-select max-w-48"
									value={projectSelectValue}
									onChange={(event) => {
										const value = event.target.value;
										setProjectKey(value);
										setPendingProject(null);
										setCreateError(null);
										setDefaultError(null);
										if (selectedNodeID && value !== "__new__" && value !== "__pending__") {
											writeNewTaskTarget({ nodeID: selectedNodeID, projectKey: value });
										}
									}}
								>
									<option value="">我的目录{root ? ` · ${root}` : ""}</option>
									{pendingProject ? (
										<option value="__pending__">{pendingProject.name}</option>
									) : null}
									{nodeProjects.map((project) => (
										<option key={project.key} value={project.key}>
											{projectDisplayName(project)}
										</option>
									))}
									<option value="__new__">＋ 新建项目</option>
								</select>
								<ChevronDown aria-hidden />
							</span>
						</label>

						{selectedProject ? (
							<Button
								type="button"
								size="sm"
								variant={isDefaultProject ? "ghost" : "outline"}
								className="h-8"
								disabled={isDefaultProject || savingDefault}
								onClick={() => void setAsDefault()}
							>
								{isDefaultProject ? "已设为默认" : savingDefault ? "保存中…" : "设为默认"}
							</Button>
						) : null}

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
							{hasModelSelection(selectedNode) && selectedNodeID && directory ? (
								<ModelPicker
									nodeID={selectedNodeID}
									engine={engineForSend ?? "opencode"}
									directory={directory}
									value={model}
									onSelect={(option) => setModel({ providerID: option.providerID, id: option.id })}
								/>
							) : null}
						</div>
					</div>

					{defaultError ? (
						<p role="alert" className="text-xs text-destructive">
							{defaultError}
						</p>
					) : null}

					<Composer
						onSend={send}
						onSendCommand={(name, text, files) => send(text, files, undefined, name)}
						catalog={catalog}
						catalogLoading={catalogLoading}
						nodeConnected={canSend}
						disabledReason={disabledReason}
						placeholder="描述你想让它完成的任务…"
						sendLabel="发送任务"
						textareaLabel="任务内容"
					/>
				</section>

				<section className="space-y-3">
					<h2 className="lework-section-title">最近会话</h2>
					{recent.length === 0 ? (
						<p className="lework-text-caption">还没有会话</p>
					) : (
						<div className="lework-card overflow-hidden">
							{recent.map((ref) => {
								const project = findProjectForSession(ref.session, projects, ref.nodeID);
								const rowNode = nodes.find((node) => node.id === ref.nodeID);
								const dot = nodeColorStyle(rowNode?.color)?.dot;
								const pendingCount = pendingOf(ref.nodeID, ref.session.id);
								const archived = isMarkedArchived(ref.nodeID, ref.session.id);
								return (
									<div
										key={sessionKey(ref.nodeID, ref.session.id)}
										className={cn(
											"group flex items-center gap-2 border-b px-3 last:border-b-0 transition-colors hover:bg-[var(--lework-surface-soft)]",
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
											className="flex min-w-0 flex-1 items-center gap-3 rounded-md py-2 text-left"
										>
											<span
												className={cn(
													"min-w-0 flex-1 truncate text-sm font-medium",
													archived && "text-muted-foreground line-through",
												)}
											>
												{ref.session.title?.trim() || ref.session.id}
											</span>
											<span className="flex shrink-0 items-center gap-1.5 lework-text-meta">
												<span className={cn("size-2 rounded-full bg-muted", dot)} />
												<span className="max-w-24 truncate">
													{project ? projectDisplayName(project) : "未分组"}
												</span>
												<span aria-hidden>·</span>
												<span className="max-w-24 truncate">{rowNode?.name ?? ref.nodeID}</span>
											</span>
											<span className="shrink-0 lework-text-caption">
												{formatRelativeTime(ref.session.updatedAt)}
											</span>
											{pendingCount > 0 ? (
												<span className="lework-chip lework-chip-warn shrink-0">
													{pendingCount} 待处理
												</span>
											) : null}
										</button>
										<Button
											size="icon-xs"
											variant="ghost"
											className="shrink-0 opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100"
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
									</div>
								);
							})}
						</div>
					)}
					{hasMoreRecent ? (
						<div className="flex justify-center">
							<Button type="button" size="sm" variant="outline" onClick={loadMoreRecent}>
								加载更多
							</Button>
						</div>
					) : null}
				</section>
			</div>

			<Dialog
				open={projectKey === "__new__"}
				onOpenChange={(open) => {
					if (!open) closeNewProject();
				}}
			>
				<DialogContent className="max-w-sm">
					<DialogHeader>
						<DialogTitle>新建项目</DialogTitle>
					</DialogHeader>
					<div className="space-y-1.5">
						<Input
							aria-label="项目名"
							value={draftName}
							onChange={(event) => {
								setDraftName(event.target.value);
								setCreateError(null);
							}}
							placeholder="项目目录名"
							disabled={creating}
							autoFocus
						/>
						{draftName && nameError ? (
							<p className="text-xs text-destructive">{nameError}</p>
						) : null}
						{createError ? <p className="text-xs text-destructive">{createError}</p> : null}
					</div>
					<DialogFooter>
						<Button type="button" variant="outline" onClick={closeNewProject} disabled={creating}>
							取消
						</Button>
						<Button
							type="button"
							onClick={() => void createProject()}
							disabled={!selectedNodeID || nameError !== null || creating}
						>
							{creating ? "创建中…" : "创建"}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}
