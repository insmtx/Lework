"use client";

import {
	ApiError,
	type NodeModelConfig,
	type NodeModelProvider,
	type NodeProviderInput,
	type NodeView,
} from "@lework/api";
import { Badge } from "@lework/ui/components/ui/badge";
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
import { Cpu, KeyRound, Loader2, Pencil, Plus, RefreshCw, Star, Trash2 } from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { PageHeader } from "../../components/page-header";
import { useControlApi } from "../../context";

interface ProviderDraft {
	id: string;
	name: string;
	baseURL: string;
	modelID: string;
	modelName: string;
	key: string;
}

const emptyDraft: ProviderDraft = {
	id: "",
	name: "",
	baseURL: "",
	modelID: "",
	modelName: "",
	key: "",
};

function errorMessage(caught: unknown): string {
	if (caught instanceof ApiError) {
		if (caught.code === "capability_unavailable") return "节点 agent 版本过旧，请升级";
		if (caught.code === "node_offline") return "电脑离线，无法读取配置";
		if (caught.status === 401) return "登录已过期，请重新登录";
		return caught.message || "操作失败";
	}
	return caught instanceof Error ? caught.message : "网络不通，请检查服务器地址";
}

function canEditConfig(snapshot: NodeModelConfig): boolean {
	const service = snapshot.service;
	return service.running && service.overlayActive && service.managedConfig && !service.attachOnly;
}

function snapshotNotice(snapshot: NodeModelConfig): string | null {
	const service = snapshot.service;
	if (!service.running) {
		return service.attachOnly
			? "OpenCode 已停止，lework 不会接管外部实例；请重启 lework agent"
			: "OpenCode 未运行，启动后才能读取和修改模型";
	}
	if (service.overlayActive) return null;
	if (service.attachOnly) {
		return "OpenCode 由你手动启动，lework 不会接管；请停止它并重启 lework agent";
	}
	if (!service.managedConfig) {
		return "OpenCode 配置由外部 OPENCODE_CONFIG 控制，lework 无法接管";
	}
	return "配置尚未接入，重启 OpenCode 后生效";
}

function providerBadges(provider: NodeModelProvider): string[] {
	const badges: string[] = [provider.managed ? "自定义" : "内置"];
	badges.push(provider.hasKey ? "已配置密钥" : "未配置密钥");
	if (provider.activation === "disabled") badges.push("已停用");
	return badges;
}

function defaultModelID(snapshot: NodeModelConfig): string {
	if (!snapshot.default) return "";
	return `${snapshot.default.providerID}/${snapshot.default.modelID}`;
}

function validateDraft(draft: ProviderDraft): string | null {
	const id = draft.id.trim();
	if (!id) return "请填写 Provider ID";
	if (id.length > 64 || !/^[a-z0-9][a-z0-9-]*$/.test(id)) {
		return "Provider ID 只能使用小写字母、数字和 -，且以字母或数字开头";
	}
	if (!draft.name.trim()) return "请填写显示名称";
	if (!draft.baseURL.trim()) return "请填写 Base URL";
	if (!/^https?:\/\/[^/\s]+/i.test(draft.baseURL.trim())) {
		return "Base URL 必须以 http:// 或 https:// 开头";
	}
	if (!draft.modelID.trim()) return "请填写模型 ID";
	if (!draft.modelName.trim()) return "请填写模型显示名";
	return null;
}

/**
 * ModelsView 是 PC 的模型管理页：按电脑管理默认模型、Provider 与密钥。
 *
 * 模型目录来自 OpenCode 的实时快照，lework 只写默认模型与自定义 Provider；
 * 内置 Provider 的模型列表由 OpenCode 决定，因此这里不提供新增/删除模型。
 */
export function ModelsView({ nodeID, onBack }: { nodeID: string; onBack?: () => void }) {
	const { client } = useControlApi();
	const [node, setNode] = useState<NodeView | null>(null);
	const [nodeFailed, setNodeFailed] = useState(false);
	const [snapshot, setSnapshot] = useState<NodeModelConfig | null>(null);
	const [nodeLoading, setNodeLoading] = useState(true);
	const [snapshotLoading, setSnapshotLoading] = useState(false);
	const [busy, setBusy] = useState<string | null>(null);
	const [error, setError] = useState<string | null>(null);
	const [dialogError, setDialogError] = useState<string | null>(null);
	const [draft, setDraft] = useState<ProviderDraft | null>(null);
	const [editingID, setEditingID] = useState<string | null>(null);
	const [keyTarget, setKeyTarget] = useState<{ id: string; name: string } | null>(null);
	const [keyValue, setKeyValue] = useState("");
	const [integrationsOpen, setIntegrationsOpen] = useState(false);
	const [deleting, setDeleting] = useState<NodeModelProvider | null>(null);

	const loadNode = useCallback(async () => {
		if (!nodeID) {
			setNode(null);
			setNodeLoading(false);
			return;
		}
		try {
			const list = await client.listNodes();
			setNode(list.find((item) => item.id === nodeID) ?? null);
			setNodeFailed(false);
			setError(null);
		} catch (caught) {
			setNodeFailed(true);
			setError(errorMessage(caught));
		} finally {
			setNodeLoading(false);
		}
	}, [client, nodeID]);

	useEffect(() => {
		void loadNode();
	}, [loadNode]);

	const loadSnapshot = useCallback(
		async (id: string) => {
			if (!id) return;
			setSnapshot(null);
			setSnapshotLoading(true);
			setError(null);
			try {
				setSnapshot(await client.getNodeModelConfig(id));
			} catch (caught) {
				setError(errorMessage(caught));
			} finally {
				setSnapshotLoading(false);
			}
		},
		[client],
	);

	useEffect(() => {
		if (node) void loadSnapshot(node.id);
		else if (nodeFailed) void loadSnapshot(nodeID);
	}, [node, nodeFailed, nodeID, loadSnapshot]);

	const refresh = useCallback(async () => {
		if (node) {
			await loadNode();
			return;
		}
		setNodeLoading(true);
		try {
			await loadNode();
			// 快照 effect 只在 nodeFailed 变化时触发，重复失败时在这里补一次。
			if (nodeFailed) await loadSnapshot(nodeID);
		} finally {
			setNodeLoading(false);
		}
	}, [loadNode, loadSnapshot, node, nodeFailed, nodeID]);

	const editable = snapshot ? canEditConfig(snapshot) : false;
	const notice = snapshot ? snapshotNotice(snapshot) : null;
	const canStart = snapshot ? !snapshot.service.running && !snapshot.service.attachOnly : false;
	const canRestart = snapshot
		? snapshot.service.running &&
			!snapshot.service.overlayActive &&
			snapshot.service.managedConfig &&
			!snapshot.service.attachOnly
		: false;
	const providersByID = useMemo(
		() => new Map((snapshot?.providers ?? []).map((provider) => [provider.id, provider])),
		[snapshot],
	);
	const modelGroups = useMemo(() => {
		const order: string[] = [];
		const groups = new Map<string, NodeModelConfig["models"]>();
		for (const model of snapshot?.models ?? []) {
			const existing = groups.get(model.providerID);
			if (existing) {
				existing.push(model);
				continue;
			}
			groups.set(model.providerID, [model]);
			order.push(model.providerID);
		}
		return order.map((providerID) => ({
			providerID,
			name: providersByID.get(providerID)?.name ?? providerID,
			models: groups.get(providerID) ?? [],
		}));
	}, [snapshot, providersByID]);
	const currentDefault = snapshot ? defaultModelID(snapshot) : "";

	const run = async (label: string, action: () => Promise<NodeModelConfig>) => {
		setBusy(label);
		setError(null);
		try {
			setSnapshot(await action());
			return true;
		} catch (caught) {
			setError(errorMessage(caught));
			return false;
		} finally {
			setBusy(null);
		}
	};

	const applyDefault = async (value: string) => {
		if (!nodeID) return;
		await run("default", () => client.setNodeDefaultModel(nodeID, value || null));
	};

	const openAdd = () => {
		setEditingID(null);
		setDraft({ ...emptyDraft });
		setDialogError(null);
	};

	const openEdit = (provider: NodeModelProvider) => {
		setEditingID(provider.id);
		setDraft({
			id: provider.id,
			name: provider.name,
			baseURL: provider.baseURL ?? "",
			modelID: provider.modelID ?? "",
			modelName: provider.modelName ?? "",
			key: "",
		});
		setDialogError(null);
	};

	const saveProvider = async () => {
		if (!draft || !nodeID) return;
		const invalid = validateDraft(draft);
		if (invalid) {
			setDialogError(invalid);
			return;
		}
		const input: NodeProviderInput = {
			name: draft.name.trim(),
			baseURL: draft.baseURL.trim(),
			modelID: draft.modelID.trim(),
			modelName: draft.modelName.trim(),
			key: draft.key || undefined,
		};
		setBusy("provider");
		setDialogError(null);
		try {
			setSnapshot(await client.saveNodeProvider(nodeID, editingID ?? draft.id.trim(), input));
			setDraft(null);
		} catch (caught) {
			setDialogError(errorMessage(caught));
		} finally {
			setBusy(null);
		}
	};

	const openKey = (provider: NodeModelProvider | { id: string; name: string }) => {
		setKeyTarget({ id: provider.id, name: provider.name });
		setKeyValue("");
		setDialogError(null);
	};

	const saveKey = async () => {
		if (!keyTarget || !nodeID) return;
		if (!keyValue.trim()) {
			setDialogError("请填写 API Key");
			return;
		}
		setBusy("key");
		setDialogError(null);
		try {
			setSnapshot(await client.saveNodeCredential(nodeID, keyTarget.id, keyValue.trim()));
			setKeyTarget(null);
		} catch (caught) {
			setDialogError(errorMessage(caught));
		} finally {
			setBusy(null);
		}
	};

	const removeKey = async (provider: NodeModelProvider) => {
		if (!snapshot || !nodeID) return;
		const active = snapshot.credentials.filter(
			(credential) => credential.integrationID === provider.id && credential.active,
		);
		if (active.length === 0) return;
		setBusy(`key:${provider.id}`);
		setError(null);
		try {
			let next = snapshot;
			for (const credential of active) {
				next = await client.deleteNodeCredential(nodeID, credential.id);
			}
			setSnapshot(next);
		} catch (caught) {
			setError(errorMessage(caught));
		} finally {
			setBusy(null);
		}
	};

	const removeProvider = async () => {
		if (!deleting || !nodeID) return;
		setBusy("delete");
		setDialogError(null);
		try {
			setSnapshot(await client.deleteNodeProvider(nodeID, deleting.id));
			setDeleting(null);
		} catch (caught) {
			setDialogError(errorMessage(caught));
		} finally {
			setBusy(null);
		}
	};

	const runLifecycle = async (action: "start" | "restart") => {
		if (!nodeID) return;
		setBusy(action);
		setError(null);
		try {
			if (action === "start") await client.startOpenCode(nodeID);
			else await client.restartOpenCode(nodeID);
			// 与移动端一致：先给 agent 一点重启时间，再重拉快照。
			await new Promise((resolve) => setTimeout(resolve, action === "start" ? 1500 : 2000));
			await loadSnapshot(nodeID);
		} catch (caught) {
			setError(errorMessage(caught));
		} finally {
			setBusy(null);
		}
	};

	return (
		<div className="lework-page">
			<PageHeader
				icon={<Cpu className="size-4" />}
				title={node ? `${node.name} · 模型与 Provider` : "模型与 Provider"}
				description="默认模型、Provider 与 API Key 只写在这台电脑的 OpenCode 中。"
				onBack={onBack}
				backLabel="返回我的电脑"
				actions={
					<div className="flex items-center gap-2">
						<Button
							variant="outline"
							size="sm"
							onClick={() => void refresh()}
							disabled={nodeLoading || snapshotLoading}
						>
							<RefreshCw
								className={cn("size-3.5", (nodeLoading || snapshotLoading) && "animate-spin")}
							/>{" "}
							刷新
						</Button>
						<Button size="sm" onClick={openAdd} disabled={!snapshot || !editable}>
							<Plus className="size-4" /> 添加 Provider
						</Button>
					</div>
				}
			/>

			<div className="lework-page-body space-y-6">
				{error ? (
					<p
						role="alert"
						className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-sm text-destructive"
					>
						{error}
					</p>
				) : null}

				{nodeLoading ? (
					<div className="flex items-center gap-2 text-sm text-[var(--lework-text-muted)]">
						<Loader2 className="size-4 animate-spin" /> 正在加载电脑…
					</div>
				) : !node && !nodeFailed ? (
					<div className="lework-empty">
						<span className="lework-empty-icon">
							<Cpu className="size-7" />
						</span>
						<h2 className="lework-empty-title">找不到这台电脑</h2>
						<p className="lework-empty-description">
							这台电脑可能已被移除，请回到「我的电脑」重新选择。
						</p>
						{onBack ? (
							<Button variant="outline" size="sm" onClick={onBack}>
								返回我的电脑
							</Button>
						) : null}
					</div>
				) : (
					<>
						{snapshotLoading ? (
							<div className="flex items-center gap-2 text-sm text-[var(--lework-text-muted)]">
								<Loader2 className="size-4 animate-spin" /> 正在读取模型配置…
							</div>
						) : !snapshot ? (
							<div className="lework-empty">
								<span className="lework-empty-icon">
									<Cpu className="size-7" />
								</span>
								<h2 className="lework-empty-title">无法读取配置</h2>
								<p className="lework-empty-description">{error ?? "请确认电脑在线后重试。"}</p>
								{onBack ? (
									<Button variant="outline" size="sm" onClick={onBack}>
										返回我的电脑
									</Button>
								) : null}
							</div>
						) : (
							<>
								{notice ? (
									<section className="lework-card px-4 py-3">
										<h2 className="lework-card-title">状态</h2>
										<p className="mt-0.5 rounded-lg border border-[var(--lework-warning-border)] bg-[var(--lework-warning-soft)] px-3 py-2 text-sm text-[var(--lework-warning)]">
											{notice}
										</p>
										<div className="mt-3 flex flex-wrap items-center gap-2">
											{canStart ? (
												<Button
													size="sm"
													disabled={busy !== null}
													onClick={() => void runLifecycle("start")}
												>
													{busy === "start" ? <Loader2 className="size-3.5 animate-spin" /> : null}
													启动 OpenCode
												</Button>
											) : null}
											{canRestart ? (
												<Button
													size="sm"
													disabled={busy !== null}
													onClick={() => void runLifecycle("restart")}
												>
													{busy === "restart" ? (
														<Loader2 className="size-3.5 animate-spin" />
													) : null}
													重启 OpenCode
												</Button>
											) : null}
										</div>
									</section>
								) : null}

								<section className="lework-card px-4 py-3">
									<h2 className="lework-card-title">默认模型</h2>
									<p className="mt-0.5 lework-text-caption">
										只对之后创建的会话生效，项目配置可以覆盖它。
									</p>
									<div className="mt-3 max-w-md">
										<span className="lework-select-wrap">
											<select
												aria-label="默认模型"
												className="lework-select w-full"
												value={currentDefault}
												disabled={!editable || busy !== null}
												onChange={(event) => void applyDefault(event.target.value)}
											>
												<option value="">跟随引擎默认</option>
												{modelGroups.map((group) => (
													<optgroup
														key={group.providerID}
														label={`${group.name} (${group.providerID})`}
													>
														{group.models.map((model) => (
															<option key={model.id} value={model.id}>
																{model.name || model.id}
															</option>
														))}
													</optgroup>
												))}
											</select>
										</span>
									</div>
								</section>

								<section className="lework-card px-4 py-3">
									<div className="flex flex-wrap items-start justify-between gap-3">
										<div>
											<h2 className="lework-card-title">Provider</h2>
											<p className="mt-0.5 lework-text-caption">
												密钥只保存在这台电脑的 OpenCode 中；内置 Provider 的模型由 OpenCode 提供。
											</p>
										</div>
										<div className="flex items-center gap-2">
											<Button
												size="sm"
												variant="outline"
												disabled={!editable || busy !== null || snapshot.integrations.length === 0}
												onClick={() => {
													setDialogError(null);
													setIntegrationsOpen(true);
												}}
											>
												接入官方 Provider
											</Button>
											<Button
												size="sm"
												variant="outline"
												disabled={!editable || busy !== null}
												onClick={openAdd}
											>
												<Plus className="size-4" /> 自定义 OpenAI 兼容
											</Button>
										</div>
									</div>

									{snapshot.providers.length === 0 ? (
										<p className="mt-3 text-sm text-[var(--lework-text-muted)]">
											还没有可用的 Provider。
										</p>
									) : (
										<ul className="mt-3 divide-y divide-[var(--lework-control-border)]">
											{snapshot.providers.map((provider) => (
												<li
													key={provider.id}
													className="flex flex-wrap items-center gap-x-3 gap-y-2 py-3 first:pt-0 last:pb-0"
												>
													<div className="flex min-w-0 flex-1 flex-col gap-1">
														<div className="flex flex-wrap items-center gap-2">
															<span className="truncate text-sm font-medium text-[var(--lework-text-strong)]">
																{provider.name}
															</span>
															<code className="lework-text-micro text-[var(--lework-text-muted)]">
																{provider.id}
															</code>
															{providerBadges(provider).map((badge) => (
																<Badge key={badge} variant="outline">
																	{badge}
																</Badge>
															))}
														</div>
														{provider.managed ? (
															<p className="lework-text-caption">
																{provider.baseURL} · {provider.modelName || provider.modelID}
															</p>
														) : null}
													</div>
													<div className="flex shrink-0 flex-wrap items-center gap-1">
														<Button
															size="sm"
															variant="ghost"
															disabled={!editable || busy !== null}
															onClick={() => openKey(provider)}
														>
															<KeyRound className="size-3.5" />
															{provider.hasKey ? "更换密钥" : "设置密钥"}
														</Button>
														{provider.hasKey ? (
															<Button
																size="sm"
																variant="ghost"
																disabled={!editable || busy !== null}
																onClick={() => void removeKey(provider)}
															>
																移除密钥
															</Button>
														) : null}
														{provider.managed ? (
															<Button
																size="sm"
																variant="ghost"
																disabled={!editable || busy !== null}
																onClick={() => openEdit(provider)}
															>
																<Pencil className="size-3.5" /> 编辑
															</Button>
														) : null}
														{provider.managed ? (
															<Button
																size="sm"
																variant="ghost"
																className="text-[var(--lework-danger)]"
																disabled={!editable || busy !== null}
																onClick={() => {
																	setDialogError(null);
																	setDeleting(provider);
																}}
															>
																<Trash2 className="size-3.5" /> 删除
															</Button>
														) : null}
													</div>
												</li>
											))}
										</ul>
									)}
								</section>

								<section className="lework-card px-4 py-3">
									<h2 className="lework-card-title">模型</h2>
									<p className="mt-0.5 lework-text-caption">
										模型目录由 OpenCode 提供；自定义 Provider 的模型随 Provider 配置维护。
									</p>
									{modelGroups.length === 0 ? (
										<p className="mt-3 text-sm text-[var(--lework-text-muted)]">
											还没有可用模型，先配置 Provider 与密钥。
										</p>
									) : (
										<div className="mt-3 space-y-4">
											{modelGroups.map((group) => (
												<div key={group.providerID}>
													<div className="flex items-center gap-2">
														<h3 className="text-xs font-medium text-[var(--lework-text-strong)]">
															{group.name}
														</h3>
														<code className="lework-text-micro text-[var(--lework-text-subtle)]">
															{group.providerID}
														</code>
													</div>
													<ul className="mt-1 divide-y divide-[var(--lework-control-border)]">
														{group.models.map((model) => {
															const isDefault = model.id === currentDefault;
															return (
																<li
																	key={model.id}
																	className="flex flex-wrap items-center gap-2 py-2"
																>
																	<div className="min-w-0 flex-1">
																		<p className="truncate text-sm text-[var(--lework-text)]">
																			{model.name || model.id}
																		</p>
																		<code className="lework-text-micro text-[var(--lework-text-subtle)]">
																			{model.id}
																		</code>
																	</div>
																	{isDefault ? (
																		<Badge variant="secondary">
																			<Star className="size-3" /> 默认
																		</Badge>
																	) : (
																		<Button
																			size="sm"
																			variant="ghost"
																			disabled={!editable || busy !== null}
																			onClick={() => void applyDefault(model.id)}
																		>
																			设为默认
																		</Button>
																	)}
																</li>
															);
														})}
													</ul>
												</div>
											))}
										</div>
									)}
								</section>
							</>
						)}
					</>
				)}
			</div>

			<Dialog
				open={draft !== null}
				onOpenChange={(open) => {
					if (!open) setDraft(null);
				}}
			>
				<DialogContent className="max-w-md">
					<DialogHeader>
						<DialogTitle>{editingID ? "编辑 Provider" : "添加自定义 Provider"}</DialogTitle>
					</DialogHeader>
					{draft ? (
						<div className="space-y-3">
							<label htmlFor="provider-id" className="block space-y-1">
								<span className="text-xs text-[var(--lework-text-muted)]">Provider ID</span>
								<Input
									id="provider-id"
									aria-label="Provider ID"
									value={draft.id}
									disabled={editingID !== null || busy !== null}
									placeholder="例如 my-proxy"
									onChange={(event) => setDraft({ ...draft, id: event.target.value })}
								/>
							</label>
							<label htmlFor="provider-name" className="block space-y-1">
								<span className="text-xs text-[var(--lework-text-muted)]">显示名称</span>
								<Input
									id="provider-name"
									aria-label="显示名称"
									value={draft.name}
									disabled={busy !== null}
									onChange={(event) => setDraft({ ...draft, name: event.target.value })}
								/>
							</label>
							<label htmlFor="provider-base-url" className="block space-y-1">
								<span className="text-xs text-[var(--lework-text-muted)]">Base URL</span>
								<Input
									id="provider-base-url"
									aria-label="Base URL"
									value={draft.baseURL}
									disabled={busy !== null}
									placeholder="https://api.example.com/v1"
									onChange={(event) => setDraft({ ...draft, baseURL: event.target.value })}
								/>
							</label>
							<div className="flex gap-2">
								<label htmlFor="provider-model-id" className="block flex-1 space-y-1">
									<span className="text-xs text-[var(--lework-text-muted)]">模型 ID</span>
									<Input
										id="provider-model-id"
										aria-label="模型 ID"
										value={draft.modelID}
										disabled={busy !== null}
										onChange={(event) => setDraft({ ...draft, modelID: event.target.value })}
									/>
								</label>
								<label htmlFor="provider-model-name" className="block flex-1 space-y-1">
									<span className="text-xs text-[var(--lework-text-muted)]">模型显示名</span>
									<Input
										id="provider-model-name"
										aria-label="模型显示名"
										value={draft.modelName}
										disabled={busy !== null}
										onChange={(event) => setDraft({ ...draft, modelName: event.target.value })}
									/>
								</label>
							</div>
							<label htmlFor="provider-key" className="block space-y-1">
								<span className="text-xs text-[var(--lework-text-muted)]">API Key</span>
								<Input
									id="provider-key"
									aria-label="API Key"
									type="password"
									value={draft.key}
									disabled={busy !== null}
									placeholder={editingID ? "留空表示不改动现有密钥" : "可选，也可以稍后设置"}
									onChange={(event) => setDraft({ ...draft, key: event.target.value })}
								/>
							</label>
							{dialogError ? (
								<p
									role="alert"
									className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
								>
									{dialogError}
								</p>
							) : null}
						</div>
					) : null}
					<DialogFooter>
						<Button
							type="button"
							variant="outline"
							disabled={busy !== null}
							onClick={() => setDraft(null)}
						>
							取消
						</Button>
						<Button type="button" disabled={busy !== null} onClick={() => void saveProvider()}>
							{busy === "provider" ? <Loader2 className="size-3.5 animate-spin" /> : null}
							保存
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>

			<Dialog
				open={integrationsOpen}
				onOpenChange={(open) => {
					if (!open) setIntegrationsOpen(false);
				}}
			>
				<DialogContent className="max-w-sm">
					<DialogHeader>
						<DialogTitle>接入官方 Provider</DialogTitle>
					</DialogHeader>
					<p className="text-xs text-[var(--lework-text-muted)]">
						选择 Provider 后填写 API Key；模型列表由 OpenCode 自动同步。
					</p>
					<div className="flex flex-col gap-1">
						{(snapshot?.integrations ?? []).map((integration) => (
							<Button
								key={integration.id}
								type="button"
								variant="outline"
								className="justify-start"
								onClick={() => {
									setIntegrationsOpen(false);
									openKey(integration);
								}}
							>
								{integration.name}
								<code className="ml-auto lework-text-micro text-[var(--lework-text-subtle)]">
									{integration.id}
								</code>
							</Button>
						))}
					</div>
					<DialogFooter>
						<Button type="button" variant="outline" onClick={() => setIntegrationsOpen(false)}>
							取消
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>

			<Dialog
				open={keyTarget !== null}
				onOpenChange={(open) => {
					if (!open) setKeyTarget(null);
				}}
			>
				<DialogContent className="max-w-sm">
					<DialogHeader>
						<DialogTitle>{keyTarget?.name ?? ""} 的 API Key</DialogTitle>
					</DialogHeader>
					<label htmlFor="provider-key-value" className="block space-y-1">
						<span className="text-xs text-[var(--lework-text-muted)]">API Key</span>
						<Input
							id="provider-key-value"
							aria-label="API Key"
							type="password"
							value={keyValue}
							disabled={busy !== null}
							onChange={(event) => setKeyValue(event.target.value)}
						/>
					</label>
					{dialogError ? (
						<p
							role="alert"
							className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
						>
							{dialogError}
						</p>
					) : null}
					<DialogFooter>
						<Button
							type="button"
							variant="outline"
							disabled={busy !== null}
							onClick={() => setKeyTarget(null)}
						>
							取消
						</Button>
						<Button type="button" disabled={busy !== null} onClick={() => void saveKey()}>
							{busy === "key" ? <Loader2 className="size-3.5 animate-spin" /> : null}
							保存
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>

			<Dialog
				open={deleting !== null}
				onOpenChange={(open) => {
					if (!open) setDeleting(null);
				}}
			>
				<DialogContent className="max-w-sm">
					<DialogHeader>
						<DialogTitle>删除 Provider</DialogTitle>
					</DialogHeader>
					<p className="text-xs text-[var(--lework-text-muted)]">
						确定删除「{deleting?.name ?? ""}」？会移除 lework 管理的 Provider
						配置，并尽力删除它的密钥。
					</p>
					{dialogError ? (
						<p
							role="alert"
							className="rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2 text-xs text-destructive"
						>
							{dialogError}
						</p>
					) : null}
					<DialogFooter>
						<Button
							type="button"
							variant="outline"
							disabled={busy !== null}
							onClick={() => setDeleting(null)}
						>
							取消
						</Button>
						<Button
							type="button"
							variant="destructive"
							disabled={busy !== null}
							onClick={() => void removeProvider()}
						>
							{busy === "delete" ? <Loader2 className="size-3.5 animate-spin" /> : null}
							删除
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}
