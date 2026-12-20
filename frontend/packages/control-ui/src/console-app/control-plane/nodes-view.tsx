"use client";

import { ApiError } from "@lework/api";
import { Badge } from "@lework/ui/components/ui/badge";
import { Button } from "@lework/ui/components/ui/button";
import { Input } from "@lework/ui/components/ui/input";
import { cn } from "@lework/ui/lib/utils";
import {
	Check,
	Copy,
	Cpu,
	Loader2,
	Pencil,
	Play,
	Plus,
	RefreshCw,
	RotateCcw,
	Server,
	Square,
	Terminal,
	Trash2,
	X,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { NodeColorPicker } from "../../components/node-color-picker";
import { PageHeader } from "../../components/page-header";
import { useControlApi } from "../../context";
import type { ClaimCode, ClaimPreview, NodeHealth, NodeView } from "../../types";

type Action = "start" | "restart" | "stop";

function shortTime(value?: string): string {
	if (!value) return "未知";
	const date = new Date(value);
	if (Number.isNaN(date.getTime())) return "未知";
	return date.toLocaleString();
}

/**
 * NodesView 是 PC 的节点管理页：查看在线状态、启停 OpenCode、认领或移除节点、设置身份色。
 *
 * 两个认领方向共用控制面的短期码：网页出码后到机器执行 `lework agent --code`，
 * 或机器已运行时显示的 5 位码在网页输入即可认领。两者都不要求节点开入站端口。
 */
export function NodesView({
	onOpenModels,
	onOpenCommands,
}: {
	onOpenModels?: (nodeID: string) => void;
	onOpenCommands?: (nodeID: string) => void;
} = {}) {
	const { client } = useControlApi();
	const [nodes, setNodes] = useState<NodeView[]>([]);
	const [health, setHealth] = useState<Record<string, NodeHealth | null>>({});
	const [loading, setLoading] = useState(true);
	const [error, setError] = useState<string | null>(null);
	const [busy, setBusy] = useState<string | null>(null);
	const [claim, setClaim] = useState<ClaimCode | null>(null);
	const [claiming, setClaiming] = useState(false);
	const [claimCode, setClaimCode] = useState("");
	const [preview, setPreview] = useState<ClaimPreview | null>(null);
	const [previewing, setPreviewing] = useState(false);
	const [confirming, setConfirming] = useState(false);
	const [needsAccount, setNeedsAccount] = useState(false);
	const [copied, setCopied] = useState(false);
	const [confirmDelete, setConfirmDelete] = useState<string | null>(null);
	const [renamingNodeID, setRenamingNodeID] = useState<string | null>(null);
	const [nameDraft, setNameDraft] = useState("");
	const [renaming, setRenaming] = useState(false);

	const load = useCallback(async () => {
		try {
			const list = await client.listNodes();
			setNodes(list);
			setError(null);
			const connected = list.filter((node) => node.connected);
			const results = await Promise.allSettled(
				connected.map((node) => client.getNodeHealth(node.id)),
			);
			const next: Record<string, NodeHealth | null> = {};
			connected.forEach((node, index) => {
				const result = results[index];
				next[node.id] = result && result.status === "fulfilled" ? result.value : null;
			});
			setHealth(next);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法加载节点");
		} finally {
			setLoading(false);
		}
	}, [client]);

	useEffect(() => {
		void load();
	}, [load]);

	useEffect(() => {
		const timer = setInterval(() => void load(), 15_000);
		return () => clearInterval(timer);
	}, [load]);

	const runLifecycle = async (node: NodeView, action: Action) => {
		setBusy(`${node.id}:${action}`);
		setError(null);
		try {
			const call =
				action === "start"
					? client.startOpenCode
					: action === "restart"
						? client.restartOpenCode
						: client.stopOpenCode;
			await call(node.id);
			await load();
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : `无法${action} OpenCode`);
		} finally {
			setBusy(null);
		}
	};

	const removeNode = async (node: NodeView) => {
		setBusy(`${node.id}:delete`);
		setError(null);
		try {
			await client.deleteNode(node.id);
			setConfirmDelete(null);
			await load();
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法移除节点");
		} finally {
			setBusy(null);
		}
	};

	const createClaim = async () => {
		setClaiming(true);
		setError(null);
		setCopied(false);
		try {
			setClaim(await client.createClaim());
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法生成认领码");
		} finally {
			setClaiming(false);
		}
	};

	const reportClaimError = (caught: unknown, fallback: string) => {
		// 未登录控制面时认领接口回 403 user_required；这不是普通错误，交给专门的引导卡片。
		if (caught instanceof ApiError && caught.status === 403 && caught.code === "user_required") {
			setNeedsAccount(true);
			setPreview(null);
			setError(null);
			return;
		}
		setError(caught instanceof Error ? caught.message : fallback);
	};

	const previewClaim = async () => {
		const code = claimCode.trim();
		if (!code) return;
		setPreviewing(true);
		setError(null);
		setPreview(null);
		try {
			setPreview(await client.claimPreview(code));
		} catch (caught) {
			reportClaimError(caught, "无法预览配对码");
		} finally {
			setPreviewing(false);
		}
	};

	const confirmClaim = async () => {
		const code = preview?.code ?? claimCode.trim();
		setConfirming(true);
		setError(null);
		try {
			await client.claimConfirm(code);
			setClaimCode("");
			setPreview(null);
			void load();
		} catch (caught) {
			reportClaimError(caught, "无法认领节点");
		} finally {
			setConfirming(false);
		}
	};

	const startRenameNode = (node: NodeView) => {
		setRenamingNodeID(node.id);
		setNameDraft(node.name);
		setError(null);
	};

	const submitNodeRename = async (node: NodeView) => {
		// 回车可能比 React 重渲染更早触发第二次提交，先挡住在途请求。
		if (renaming) return;
		const name = nameDraft.trim();
		// 名字没变就不打扰服务端，直接收起编辑器。
		if (name === node.name) {
			setRenamingNodeID(null);
			return;
		}
		setRenaming(true);
		setError(null);
		try {
			// 空串会把展示名恢复成 agent 上报的主机名，直接交给服务端处理。
			const updated = await client.renameNode(node.id, name);
			setNodes((current) => current.map((item) => (item.id === node.id ? updated : item)));
			setRenamingNodeID(null);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法重命名节点");
		} finally {
			setRenaming(false);
		}
	};

	const applyNodeColor = async (node: NodeView, color: string) => {
		setError(null);
		try {
			await client.setNodeColor(node.id, color);
			setNodes((current) =>
				current.map((item) => (item.id === node.id ? { ...item, color } : item)),
			);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "无法设置节点颜色");
		}
	};

	const copyClaim = async () => {
		if (!claim) return;
		try {
			await navigator.clipboard.writeText(`lework agent --code ${claim.code}`);
			setCopied(true);
		} catch {
			// 剪贴板不可用时保留可见文本，用户仍可手抄。
		}
	};

	return (
		<div className="lework-page">
			<PageHeader
				icon={<Server className="size-4" />}
				title="节点"
				description="节点主动出站连接控制面，不需要开放端口；在这里认领新机器或启停 OpenCode。"
				meta={
					<span>
						{nodes.filter((node) => node.connected).length}/{nodes.length} 个节点在线
					</span>
				}
				actions={
					<>
						<Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
							<RefreshCw className={cn("size-3.5", loading && "animate-spin")} /> 刷新
						</Button>
						<Button size="sm" onClick={() => void createClaim()} disabled={claiming}>
							{claiming ? (
								<Loader2 className="size-3.5 animate-spin" />
							) : (
								<Plus className="size-4" />
							)}
							生成认领码
						</Button>
					</>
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

				<div className="space-y-6">
					<section className="lework-card px-4 py-3">
						<div className="flex flex-wrap items-center gap-3">
							<div className="min-w-0 flex-1">
								<h2 className="lework-card-title">连接新机器</h2>
								<p className="mt-0.5 lework-text-caption">
									在目标机器上启动 lework agent，会显示 5 位配对码，在这里输入即可认领。
								</p>
							</div>
							{needsAccount ? (
								<div className="flex items-center gap-3 rounded-xl border border-[var(--lework-warning-border)] bg-[var(--lework-warning-soft)] px-3 py-2 text-sm text-[var(--lework-warning)]">
									需要控制面账号：请先登录控制面后再认领
									<Button size="sm" variant="outline" onClick={() => window.location.reload()}>
										重新加载
									</Button>
								</div>
							) : (
								<div className="flex items-center gap-2">
									<Input
										aria-label="配对码"
										inputMode="numeric"
										maxLength={5}
										value={claimCode}
										onChange={(event) => {
											setClaimCode(event.target.value);
											// 预览只属于生成它的那个码，输入一变就作废，避免认领旧码。
											setPreview(null);
										}}
										placeholder="5 位配对码"
										className="h-9 w-40 font-mono tracking-[0.3em]"
									/>
									<Button
										size="sm"
										variant="outline"
										disabled={previewing || claimCode.trim().length === 0}
										onClick={() => void previewClaim()}
									>
										{previewing ? <Loader2 className="size-3.5 animate-spin" /> : null}
										预览
									</Button>
								</div>
							)}
						</div>
						{preview ? (
							<div className="mt-3 flex flex-wrap items-center gap-3 rounded-xl bg-[var(--lework-surface-soft)] px-3 py-2.5">
								<div className="min-w-0 flex-1">
									<p className="text-sm font-medium text-[var(--lework-text-strong)]">
										{preview.node_name}
									</p>
									<p className="mt-0.5 text-xs text-[var(--lework-text-muted)]">
										{preview.os}/{preview.arch} · v{preview.agent_version} · 配对码在{" "}
										{shortTime(preview.expires_at)} 前有效
									</p>
								</div>
								<Button size="sm" onClick={() => void confirmClaim()} disabled={confirming}>
									{confirming ? (
										<Loader2 className="size-3.5 animate-spin" />
									) : (
										<Check className="size-3.5" />
									)}
									认领
								</Button>
							</div>
						) : null}
					</section>

					{claim ? (
						<section className="lework-card p-5">
							<div className="flex items-start justify-between gap-4">
								<div>
									<h2 className="lework-card-title">在这台机器上执行</h2>
									<p className="mt-1 lework-text-caption">
										代码{" "}
										{claim.expires_at ? `在 ${shortTime(claim.expires_at)} 前有效` : "短期有效"}；
										节点连上后会自动出现在列表里。
									</p>
								</div>
								<Button variant="ghost" size="sm" onClick={() => setClaim(null)}>
									关闭
								</Button>
							</div>
							<div className="mt-3 flex items-center gap-2 rounded-xl bg-[var(--lework-surface-soft)] px-3 py-2.5">
								<code className="min-w-0 flex-1 overflow-x-auto font-mono text-sm text-[var(--lework-text)]">
									lework agent --code {claim.code}
								</code>
								<Button size="sm" variant="outline" onClick={() => void copyClaim()}>
									{copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
									{copied ? "已复制" : "复制"}
								</Button>
							</div>
						</section>
					) : null}

					{loading && nodes.length === 0 ? (
						<div className="flex items-center gap-2 text-sm text-[var(--lework-text-muted)]">
							<Loader2 className="size-4 animate-spin" /> 正在加载节点…
						</div>
					) : nodes.length === 0 ? (
						<div className="lework-empty">
							<span className="lework-empty-icon">
								<Server className="size-7" />
							</span>
							<h2 className="lework-empty-title">还没有节点</h2>
							<p className="lework-empty-description">
								点击「生成认领码」在目标机器上执行命令，或在上方输入机器显示的配对码直接认领。
							</p>
						</div>
					) : (
						<div className="flex flex-col gap-3">
							{nodes.map((node) => {
								const state = health[node.id];
								const lifecycleBusy = busy?.startsWith(`${node.id}:`);
								return (
									<article key={node.id} className="lework-card px-4 py-3">
										<div className="flex flex-wrap items-center gap-x-3 gap-y-2">
											<div className="flex min-w-0 flex-1 items-center gap-2">
												{renamingNodeID === node.id ? (
													<form
														onSubmit={(event) => {
															event.preventDefault();
															void submitNodeRename(node);
														}}
														className="flex items-center gap-1"
													>
														<Input
															autoFocus
															aria-label="节点显示名"
															value={nameDraft}
															onChange={(event) => setNameDraft(event.target.value)}
															onKeyDown={(event) => {
																if (event.key === "Escape") setRenamingNodeID(null);
															}}
															placeholder="显示名（留空恢复主机名）"
															className="h-8 w-44"
														/>
														<Button
															type="submit"
															size="icon-xs"
															disabled={renaming}
															aria-label="保存节点名"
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
															onClick={() => setRenamingNodeID(null)}
															aria-label="取消重命名"
														>
															<X className="size-3.5" />
														</Button>
													</form>
												) : (
													<>
														<span
															className={cn(
																"size-2 shrink-0 rounded-full",
																node.connected
																	? "bg-[var(--lework-success)]"
																	: "bg-[var(--lework-text-subtle)]",
															)}
														/>
														<h2 className="truncate lework-card-title">{node.name}</h2>
														<span
															className={cn(
																"lework-chip shrink-0",
																node.connected ? "lework-chip-online" : "lework-chip-neutral",
															)}
														>
															{node.connected ? "在线" : "离线"}
														</span>
													</>
												)}
											</div>

											<Badge variant={state?.running ? "secondary" : "outline"}>
												{state
													? state.running
														? "OpenCode 运行中"
														: "OpenCode 已停止"
													: "状态未知"}
											</Badge>

											{renamingNodeID === node.id ? null : (
												<div className="flex shrink-0 items-center gap-1">
													<Button
														size="icon-xs"
														variant="ghost"
														aria-label={`重命名 ${node.name}`}
														onClick={() => startRenameNode(node)}
													>
														<Pencil className="size-3.5" />
													</Button>
													<NodeColorPicker
														nodeName={node.name}
														value={node.color}
														onSelect={(color) => applyNodeColor(node, color)}
													/>
												</div>
											)}

											<div className="flex shrink-0 items-center gap-1.5">
												<Button size="sm" variant="outline" onClick={() => onOpenModels?.(node.id)}>
													<Cpu className="size-3.5" /> 模型
												</Button>
												{onOpenCommands ? (
													<Button
														size="sm"
														variant="outline"
														onClick={() => onOpenCommands(node.id)}
													>
														<Terminal className="size-3.5" /> 命令
													</Button>
												) : null}
												<Button
													size="sm"
													variant="outline"
													disabled={!node.connected || lifecycleBusy || state?.running === true}
													onClick={() => void runLifecycle(node, "start")}
												>
													{busy === `${node.id}:start` ? (
														<Loader2 className="size-3.5 animate-spin" />
													) : (
														<Play className="size-3.5" />
													)}
													启动
												</Button>
												<Button
													size="sm"
													variant="outline"
													disabled={!node.connected || lifecycleBusy}
													onClick={() => void runLifecycle(node, "restart")}
												>
													{busy === `${node.id}:restart` ? (
														<Loader2 className="size-3.5 animate-spin" />
													) : (
														<RotateCcw className="size-3.5" />
													)}
													重启
												</Button>
												<Button
													size="sm"
													variant="outline"
													disabled={!node.connected || lifecycleBusy || state?.running === false}
													onClick={() => void runLifecycle(node, "stop")}
												>
													{busy === `${node.id}:stop` ? (
														<Loader2 className="size-3.5 animate-spin" />
													) : (
														<Square className="size-3.5" />
													)}
													停止
												</Button>
											</div>

											<div className="shrink-0">
												{confirmDelete === node.id ? (
													<div className="flex items-center gap-1">
														<Button
															size="sm"
															variant="destructive"
															disabled={busy === `${node.id}:delete`}
															onClick={() => void removeNode(node)}
														>
															{busy === `${node.id}:delete` ? (
																<Loader2 className="size-3.5 animate-spin" />
															) : (
																<Check className="size-3.5" />
															)}
															确认移除
														</Button>
														<Button
															size="sm"
															variant="ghost"
															onClick={() => setConfirmDelete(null)}
														>
															取消
														</Button>
													</div>
												) : (
													<Button
														size="sm"
														variant="ghost"
														className="text-[var(--lework-danger)]"
														onClick={() => setConfirmDelete(node.id)}
													>
														<Trash2 className="size-3.5" /> 移除
													</Button>
												)}
											</div>
										</div>

										<p className="mt-1 lework-text-caption">
											{node.os}/{node.arch} · v{node.agent_version} · 最后在线{" "}
											{shortTime(node.last_seen)}
										</p>

										{node.workspace_roots?.length ? (
											<div className="mt-2 flex flex-wrap gap-1.5">
												{node.workspace_roots.map((root) => (
													<code
														key={root}
														className="max-w-full truncate rounded bg-[var(--lework-surface-soft)] px-1.5 py-0.5 lework-text-micro text-[var(--lework-text-muted)]"
													>
														{root}
													</code>
												))}
											</div>
										) : null}
									</article>
								);
							})}
						</div>
					)}
				</div>
			</div>
		</div>
	);
}
