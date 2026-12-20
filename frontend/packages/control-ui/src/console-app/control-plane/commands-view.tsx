"use client";

import {
	ApiError,
	type CommandScope,
	type Engine,
	type NodeCommand,
	type NodeView,
	type ProjectSummary,
} from "@lework/api";
import { Badge } from "@lework/ui/components/ui/badge";
import { Button } from "@lework/ui/components/ui/button";
import { Input } from "@lework/ui/components/ui/input";
import { Textarea } from "@lework/ui/components/ui/textarea";
import { cn } from "@lework/ui/lib/utils";
import { Loader2, Pencil, Plus, RefreshCw, Terminal, Trash2 } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { PageHeader } from "../../components/page-header";
import { useControlApi } from "../../context";
import { availableEngines, engineLabel } from "../../engines";
import { projectNodeCanonical } from "./project-node";

const commandNamePattern = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/;

function errorMessage(caught: unknown): string {
	if (caught instanceof ApiError) {
		if (caught.code === "capability_unavailable") return "节点 agent 版本过旧，请升级";
		if (caught.code === "command_exists") return "同名命令已存在";
		if (caught.code === "not_found") return "命令不存在或已被删除";
		if (caught.code === "node_offline") return "电脑离线，无法读取命令";
		if (caught.status === 401) return "登录已过期，请重新登录";
		return caught.message || "操作失败";
	}
	return caught instanceof Error ? caught.message : "网络不通，请检查服务器地址";
}

function commandHint(engine: Engine): string {
	if (engine === "pi") return "提示词中可使用 $ARGUMENTS、$@、$1 等变量。";
	if (engine === "codex") return "保存到 prompts 目录，使用时输入 /prompts:<name>。";
	return "提示词中可使用 $ARGUMENTS、$1 等变量。";
}

/**
 * CommandsView 是 PC 的自定义斜杠命令管理页：按电脑、引擎与作用域查看、新增、删除命令。
 *
 * 命令目录由节点 agent 按引擎规则解析，因此这里只传作用域与项目目录，
 * 不拼接配置路径；内置命令只读，删除只针对受管目录里的自定义文件。
 */
export function CommandsView({ nodeID, onBack }: { nodeID?: string; onBack?: () => void }) {
	const { client } = useControlApi();
	const [nodes, setNodes] = useState<NodeView[]>([]);
	const [projects, setProjects] = useState<ProjectSummary[]>([]);
	const [nodesLoading, setNodesLoading] = useState(true);
	const [loadError, setLoadError] = useState<string | null>(null);
	const [selectedNodeID, setSelectedNodeID] = useState(nodeID ?? "");
	const [engine, setEngine] = useState<Engine>("opencode");
	const [scope, setScope] = useState<CommandScope>("global");
	const [selectedProjectKey, setSelectedProjectKey] = useState("");
	const [commands, setCommands] = useState<NodeCommand[]>([]);
	const [commandsLoading, setCommandsLoading] = useState(false);
	const [commandsError, setCommandsError] = useState<string | null>(null);
	const [capabilityMissing, setCapabilityMissing] = useState(false);
	const [reloadToken, setReloadToken] = useState(0);
	const [editingName, setEditingName] = useState<string | null>(null);
	const [name, setName] = useState("");
	const [description, setDescription] = useState("");
	const [prompt, setPrompt] = useState("");
	const [formError, setFormError] = useState<string | null>(null);
	const [saving, setSaving] = useState(false);
	const [deleting, setDeleting] = useState<string | null>(null);
	const [confirmDelete, setConfirmDelete] = useState<string | null>(null);

	useEffect(() => {
		let cancelled = false;
		(async () => {
			try {
				const [nodeList, projectList] = await Promise.all([
					client.listNodes(),
					client.listProjects(),
				]);
				if (cancelled) return;
				setNodes(nodeList);
				setProjects(projectList);
				setSelectedNodeID((current) => {
					if (current && nodeList.some((item) => item.id === current)) return current;
					if (nodeID && nodeList.some((item) => item.id === nodeID)) return nodeID;
					return nodeList[0]?.id ?? "";
				});
				setLoadError(null);
			} catch (caught) {
				if (!cancelled) setLoadError(errorMessage(caught));
			} finally {
				if (!cancelled) setNodesLoading(false);
			}
		})();
		return () => {
			cancelled = true;
		};
	}, [client, nodeID]);

	const selectedNode = nodes.find((item) => item.id === selectedNodeID) ?? null;
	const engines = availableEngines(selectedNode);

	useEffect(() => {
		if (!engines.includes(engine)) setEngine("opencode");
	}, [engines, engine]);

	const eligibleProjects = useMemo(
		() =>
			projects.filter((project) => project.nodes.some((item) => item.node_id === selectedNodeID)),
		[projects, selectedNodeID],
	);

	useEffect(() => {
		if (eligibleProjects.length === 0) {
			if (selectedProjectKey) setSelectedProjectKey("");
			return;
		}
		if (!eligibleProjects.some((project) => project.key === selectedProjectKey)) {
			setSelectedProjectKey(eligibleProjects[0]?.key ?? "");
		}
	}, [eligibleProjects, selectedProjectKey]);

	const selectedProject =
		eligibleProjects.find((project) => project.key === selectedProjectKey) ??
		eligibleProjects[0] ??
		null;

	const capabilities = selectedNode?.capabilities ?? [];
	const hasList = capabilities.includes("command.list");
	const hasSave = capabilities.includes("command.save");
	const hasDelete = capabilities.includes("command.delete");
	const engineUnsupported = engine === "dsh";
	const codexProject = engine === "codex" && scope === "project";
	const missingProject = scope === "project" && !selectedProject;
	const canQuery = Boolean(
		selectedNode && hasList && !engineUnsupported && !codexProject && !missingProject,
	);
	const directory =
		scope === "project" && selectedProject && selectedNode
			? (projectNodeCanonical(selectedProject, selectedNode.id) ?? undefined)
			: undefined;

	useEffect(() => {
		if (!canQuery || !selectedNode) {
			setCommands([]);
			setCommandsError(null);
			setCommandsLoading(false);
			setCapabilityMissing(false);
			return;
		}
		let cancelled = false;
		setCommandsLoading(true);
		setCommandsError(null);
		setCapabilityMissing(false);
		client
			.listNodeCommands(selectedNode.id, { engine, scope, directory })
			.then((result) => {
				if (!cancelled) setCommands(result.commands);
			})
			.catch((caught) => {
				if (cancelled) return;
				if (caught instanceof ApiError && caught.code === "capability_unavailable") {
					setCapabilityMissing(true);
				} else {
					setCommandsError(errorMessage(caught));
				}
				setCommands([]);
			})
			.finally(() => {
				if (!cancelled) setCommandsLoading(false);
			});
		return () => {
			cancelled = true;
		};
	}, [client, canQuery, selectedNode, engine, scope, directory, reloadToken]);

	const refresh = useCallback(() => {
		setReloadToken((value) => value + 1);
	}, []);

	useEffect(() => {
		setEditingName(null);
	}, [selectedNodeID, engine, scope, directory]);

	const resetForm = () => {
		setEditingName(null);
		setName("");
		setDescription("");
		setPrompt("");
		setFormError(null);
	};

	const startEdit = (command: NodeCommand) => {
		setEditingName(command.name);
		setName(command.name);
		setDescription(command.description);
		setPrompt(command.prompt ?? "");
		setFormError(null);
		setConfirmDelete(null);
	};

	const submit = async () => {
		if (!selectedNode) return;
		const editing = editingName !== null;
		const trimmedName = editing ? editingName : name.trim();
		const trimmedPrompt = prompt.trim();
		if (!editing && !commandNamePattern.test(trimmedName)) {
			setFormError("命令名称需以字母或数字开头，只能包含字母、数字、- 和 _，最长 64 个字符");
			return;
		}
		if (!trimmedPrompt) {
			setFormError("请填写提示词正文");
			return;
		}
		setSaving(true);
		setFormError(null);
		try {
			await client.saveNodeCommand(selectedNode.id, {
				engine,
				scope,
				directory,
				name: trimmedName,
				description: description.trim(),
				prompt,
				...(editing ? { overwrite: true } : {}),
			});
			resetForm();
			refresh();
		} catch (caught) {
			setFormError(errorMessage(caught));
		} finally {
			setSaving(false);
		}
	};

	const remove = async (command: NodeCommand) => {
		if (!selectedNode) return;
		setDeleting(command.name);
		setCommandsError(null);
		try {
			await client.deleteNodeCommand(selectedNode.id, {
				engine,
				scope,
				directory,
				name: command.name,
			});
			setConfirmDelete(null);
			refresh();
		} catch (caught) {
			setCommandsError(errorMessage(caught));
		} finally {
			setDeleting(null);
		}
	};

	const oldAgent = Boolean(selectedNode && !hasList) || capabilityMissing;
	const unsupportedNotice = engineUnsupported
		? "该引擎不支持文件方式管理斜杠命令"
		: codexProject
			? "Codex 不支持项目作用域的自定义命令"
			: missingProject
				? "该电脑没有可用项目，请先在项目中登记工作目录"
				: oldAgent
					? "节点 agent 版本过旧，不支持自定义命令管理"
					: null;

	return (
		<div className="lework-page">
			<PageHeader
				icon={<Terminal className="size-4" />}
				title={selectedNode ? `${selectedNode.name} · 自定义命令` : "自定义命令"}
				description="查看、新增、编辑、删除这台电脑上的斜杠命令；内置命令只读。"
				onBack={onBack}
				backLabel="返回我的电脑"
				actions={
					<Button variant="outline" size="sm" onClick={refresh} disabled={!canQuery}>
						<RefreshCw className={cn("size-3.5", commandsLoading && "animate-spin")} /> 刷新
					</Button>
				}
			/>

			<div className="lework-page-body space-y-6">
				{loadError ? (
					<p
						role="alert"
						className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive"
					>
						{loadError}
					</p>
				) : null}

				{nodesLoading ? (
					<div className="flex items-center gap-2 text-sm text-[var(--lework-text-muted)]">
						<Loader2 className="size-4 animate-spin" /> 正在加载电脑…
					</div>
				) : nodes.length === 0 ? (
					<div className="lework-empty">
						<span className="lework-empty-icon">
							<Terminal className="size-7" />
						</span>
						<h2 className="lework-empty-title">还没有节点</h2>
						<p className="lework-empty-description">先认领一台电脑后再管理自定义命令。</p>
					</div>
				) : (
					<>
						<div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
							<label htmlFor="command-node" className="block space-y-1">
								<span className="text-xs text-[var(--lework-text-muted)]">节点</span>
								<select
									id="command-node"
									aria-label="节点"
									className="lework-select w-full"
									value={selectedNodeID}
									onChange={(event) => setSelectedNodeID(event.target.value)}
								>
									{nodes.map((item) => (
										<option key={item.id} value={item.id}>
											{item.name}
										</option>
									))}
								</select>
							</label>
							<label htmlFor="command-engine" className="block space-y-1">
								<span className="text-xs text-[var(--lework-text-muted)]">引擎</span>
								<select
									id="command-engine"
									aria-label="引擎"
									className="lework-select w-full"
									value={engine}
									onChange={(event) => setEngine(event.target.value as Engine)}
								>
									{engines.map((item) => (
										<option key={item} value={item}>
											{engineLabel(item)}
										</option>
									))}
								</select>
							</label>
							<label htmlFor="command-scope" className="block space-y-1">
								<span className="text-xs text-[var(--lework-text-muted)]">作用域</span>
								<select
									id="command-scope"
									aria-label="作用域"
									className="lework-select w-full"
									value={scope}
									onChange={(event) => setScope(event.target.value as CommandScope)}
								>
									<option value="global">全局</option>
									<option value="project">项目</option>
								</select>
							</label>
							{scope === "project" ? (
								<label htmlFor="command-project" className="block space-y-1">
									<span className="text-xs text-[var(--lework-text-muted)]">项目</span>
									<select
										id="command-project"
										aria-label="项目"
										className="lework-select w-full"
										value={selectedProject?.key ?? ""}
										disabled={eligibleProjects.length === 0}
										onChange={(event) => setSelectedProjectKey(event.target.value)}
									>
										{eligibleProjects.map((project) => (
											<option key={project.key} value={project.key}>
												{projectNodeCanonical(project, selectedNodeID) ?? project.canonical}
											</option>
										))}
									</select>
								</label>
							) : null}
						</div>

						{unsupportedNotice ? (
							<p className="rounded-lg border border-amber-500/30 bg-amber-500/5 px-3 py-2 text-sm text-amber-700 dark:text-amber-300">
								{unsupportedNotice}
							</p>
						) : (
							<p className="text-xs text-[var(--lework-text-muted)]">{commandHint(engine)}</p>
						)}

						{commandsError ? (
							<p
								role="alert"
								className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive"
							>
								{commandsError}
							</p>
						) : null}

						<section className="space-y-3">
							<h2 className="text-sm font-medium">命令列表</h2>
							{!canQuery ? null : commandsLoading ? (
								<div className="flex items-center gap-2 text-sm text-[var(--lework-text-muted)]">
									<Loader2 className="size-4 animate-spin" /> 正在读取命令…
								</div>
							) : commands.length === 0 ? (
								<p className="text-sm text-[var(--lework-text-muted)]">还没有自定义命令。</p>
							) : (
								<div className="space-y-2">
									{commands.map((command) => (
										<div
											key={`${command.source}:${command.name}`}
											className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--lework-border)] px-3 py-2"
										>
											<div className="min-w-0">
												<div className="flex items-center gap-2">
													<code className="text-sm font-medium">/{command.name}</code>
													<Badge variant={command.editable ? "secondary" : "outline"}>
														{command.editable ? "自定义" : "内置只读"}
													</Badge>
												</div>
												{command.description ? (
													<p className="text-xs text-[var(--lework-text-muted)]">
														{command.description}
													</p>
												) : null}
											</div>
											{command.editable ? (
												confirmDelete === command.name ? (
													<div className="flex items-center gap-1.5">
														<Button
															size="sm"
															variant="destructive"
															disabled={deleting === command.name}
															onClick={() => void remove(command)}
														>
															确认删除
														</Button>
														<Button
															size="sm"
															variant="outline"
															disabled={deleting === command.name}
															onClick={() => setConfirmDelete(null)}
														>
															取消
														</Button>
													</div>
												) : (
													<div className="flex items-center gap-1">
														{hasSave ? (
															<Button
																size="sm"
																variant="ghost"
																aria-label={`编辑 ${command.name}`}
																disabled={saving}
																onClick={() => startEdit(command)}
															>
																<Pencil className="size-3.5" />
															</Button>
														) : null}
														{hasDelete ? (
															<Button
																size="sm"
																variant="ghost"
																aria-label={`删除 ${command.name}`}
																onClick={() => setConfirmDelete(command.name)}
															>
																<Trash2 className="size-3.5" />
															</Button>
														) : null}
													</div>
												)
											) : null}
										</div>
									))}
								</div>
							)}
						</section>

						<section className="space-y-3 rounded-lg border border-[var(--lework-border)] p-4">
							<h2 className="text-sm font-medium">
								{editingName ? `编辑 /${editingName}` : "新增命令"}
							</h2>
							<div className="grid gap-3 sm:grid-cols-2">
								<label htmlFor="command-name" className="block space-y-1">
									<span className="text-xs text-[var(--lework-text-muted)]">命令名称</span>
									<Input
										id="command-name"
										aria-label="命令名称"
										value={name}
										disabled={!canQuery || !hasSave || saving || editingName !== null}
										placeholder="例如 review"
										onChange={(event) => setName(event.target.value)}
									/>
								</label>
								<label htmlFor="command-description" className="block space-y-1">
									<span className="text-xs text-[var(--lework-text-muted)]">描述</span>
									<Input
										id="command-description"
										aria-label="描述"
										value={description}
										disabled={!canQuery || !hasSave || saving}
										placeholder="可选，显示在命令列表里"
										onChange={(event) => setDescription(event.target.value)}
									/>
								</label>
							</div>
							<label htmlFor="command-prompt" className="block space-y-1">
								<span className="text-xs text-[var(--lework-text-muted)]">提示词正文</span>
								<Textarea
									id="command-prompt"
									aria-label="提示词正文"
									rows={4}
									value={prompt}
									disabled={!canQuery || !hasSave || saving}
									placeholder="命令执行的提示词内容"
									onChange={(event) => setPrompt(event.target.value)}
								/>
							</label>
							{formError ? (
								<p
									role="alert"
									className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
								>
									{formError}
								</p>
							) : null}
							<div className="flex items-center gap-2">
								<Button
									size="sm"
									disabled={!canQuery || !hasSave || saving}
									onClick={() => void submit()}
								>
									{saving ? (
										<Loader2 className="size-3.5 animate-spin" />
									) : editingName ? null : (
										<Plus className="size-4" />
									)}{" "}
									{editingName ? "保存修改" : "新增命令"}
								</Button>
								{editingName ? (
									<Button size="sm" variant="outline" disabled={saving} onClick={resetForm}>
										取消编辑
									</Button>
								) : null}
							</div>
						</section>
					</>
				)}
			</div>
		</div>
	);
}
