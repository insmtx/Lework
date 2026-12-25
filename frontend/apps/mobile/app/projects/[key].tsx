import { type ModelOption, type ModelRef, parseCommand, parseSkillMentions } from "@lework/api";
import { router, Stack, useLocalSearchParams } from "expo-router";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
	Alert,
	FlatList,
	Modal,
	Pressable,
	RefreshControl,
	StyleSheet,
	Text,
	View,
} from "react-native";
import { createClient } from "../../src/api/client";
import { type PickedAttachment, pickAttachments } from "../../src/composer/attachments";
import { createSecureDraftStore } from "../../src/composer/secure-draft";
import { newIdempotencyKey, sendToProject } from "../../src/composer/send";
import { filesRoute, sessionRoute } from "../../src/config";
import {
	projectDirectoryOnNode,
	projectDisplayName,
	resolveTarget,
} from "../../src/projects/model";
import { useProjectSchedules } from "../../src/schedules/use-project-schedules";
import {
	availableEngines,
	type Engine,
	engineLabel,
	hasModelSelection,
} from "../../src/session/engine";
import { groupModels, isCurrentModel } from "../../src/session/model";
import { selectProjectSessionRefs } from "../../src/sessions/select";
import { useCatalog } from "../../src/skills/use-catalog";
import type { Theme } from "../../src/theme/theme";
import { useThemedStyles } from "../../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../../src/ui/app-shell-context";
import { GlobalComposer } from "../../src/ui/global-composer";
import { LoadingScreen } from "../../src/ui/loading";
import { OptionSheet, type OptionSheetItem } from "../../src/ui/option-sheet";
import { SchedulePanel } from "../../src/ui/schedule-panel";
import { SessionRow } from "../../src/ui/session-row";

/** 项目页：一个项目跨节点的会话合并展示，主节点可改。 */
export default function ProjectScreen() {
	const params = useLocalSearchParams<{ key?: string | string[] }>();
	const styles = useThemedStyles(createStyles);
	const projectKey = Array.isArray(params.key) ? (params.key[0] ?? "") : (params.key ?? "");

	const {
		settings,
		settingsLoading,
		projects: projectsState,
		sessionState,
		recentSessions,
		sidebarLoading,
		refreshSessions,
	} = useAppShell();
	const {
		projects,
		nodes,
		loading,
		error,
		refresh,
		setPrimaryNode,
		setProjectArchived,
		isArchived,
		isMarkedArchived,
		setArchived,
	} = projectsState;
	const store = useMemo(() => createSecureDraftStore(), []);

	const project = useMemo(
		() => projects.find((item) => item.key === projectKey) ?? null,
		[projects, projectKey],
	);
	const projectName = project ? projectDisplayName(project) : "项目";
	useScreenTitle(projectName);
	const nodeNameByID = useMemo(
		() => Object.fromEntries(nodes.map((node) => [node.id, node.name])),
		[nodes],
	);
	const nodeColorByID = useMemo(
		() => Object.fromEntries(nodes.map((node) => [node.id, node.color ?? ""])),
		[nodes],
	);
	const onlineNodeIDs = useMemo(
		() => nodes.filter((node) => node.connected).map((node) => node.id),
		[nodes],
	);

	const onlineProjectNodes = useMemo(
		() => (project?.nodes ?? []).filter((node) => node.online).map((node) => node.node_id),
		[project],
	);
	// 会话来自根布局的事件驱动快照：只按项目过滤，不再自己拉一份。
	const sessions = useMemo(
		() =>
			project
				? selectProjectSessionRefs(recentSessions, project, projects, (ref) =>
						isArchived(ref.nodeID, ref.session.id),
					)
				: [],
		[project, projects, recentSessions, isArchived],
	);
	const schedules = useProjectSchedules(settings, project?.key ?? undefined);
	const openScheduleSession = useCallback((scheduleNodeID: string, sessionID: string) => {
		router.push(sessionRoute(scheduleNodeID, sessionID));
	}, []);

	const target = project ? resolveTarget(project, onlineNodeIDs) : null;
	const nodeID = target?.nodeID ?? null;
	const scheduleOnline = useCallback(() => nodeID !== null, [nodeID]);

	const scopeProjectKey = project?.key ?? "";
	const scopeNodeID = nodeID ?? "";
	const hasScope = scopeProjectKey !== "" && scopeNodeID !== "";

	const [draft, setDraft] = useState("");
	const [attachments, setAttachments] = useState<PickedAttachment[]>([]);
	const [sending, setSending] = useState(false);
	const [pickerOpen, setPickerOpen] = useState(false);
	const [sessionNodeID, setSessionNodeID] = useState<string | null>(null);
	const [nodeSheetOpen, setNodeSheetOpen] = useState(false);
	const [engine, setEngine] = useState<Engine>("opencode");
	const [engineSheetOpen, setEngineSheetOpen] = useState(false);
	const [model, setModel] = useState<ModelRef | null>(null);
	const [modelSheetOpen, setModelSheetOpen] = useState(false);
	const [modelOptions, setModelOptions] = useState<ModelOption[]>([]);
	const [modelLoading, setModelLoading] = useState(false);
	const [modelError, setModelError] = useState<string | null>(null);

	// 节点筛选只影响列表展示；发送目标仍由「主节点」决定。项目换掉后旧节点
	// 可能已不属于它，按「全部节点」处理。
	const activeSessionNodeID =
		project && sessionNodeID && project.nodes.some((node) => node.node_id === sessionNodeID)
			? sessionNodeID
			: null;
	const visibleSessions = activeSessionNodeID
		? sessions.filter((row) => row.nodeID === activeSessionNodeID)
		: sessions;

	const targetNode = useMemo(
		() => nodes.find((node) => node.id === nodeID) ?? null,
		[nodes, nodeID],
	);
	const engineOptions = useMemo(() => availableEngines(targetNode), [targetNode]);
	// 项目主节点可以切换；选中的引擎在当前节点不支持时回到 opencode。
	const effectiveEngine: Engine = engineOptions.includes(engine) ? engine : "opencode";
	const projectDirectory = project && nodeID ? projectDirectoryOnNode(project, nodeID) : "";
	const catalogClient = useMemo(() => (settings ? createClient(settings) : null), [settings]);
	const { catalog } = useCatalog(
		catalogClient,
		nodeID ?? "",
		projectDirectory || undefined,
		effectiveEngine === "opencode",
	);

	const modelLabel = useMemo(() => {
		if (!model) return "默认";
		return modelOptions.find((option) => isCurrentModel(option, model))?.name ?? model.id;
	}, [model, modelOptions]);
	const modelItems = useMemo<OptionSheetItem[]>(() => {
		const items: OptionSheetItem[] = [];
		for (const grouped of groupModels({ models: modelOptions })) {
			for (const option of grouped.models) {
				items.push({
					key: `${option.providerID ?? ""}:${option.id}`,
					label: option.name || option.id,
					detail: option.providerID,
					group: grouped.group,
					selected: isCurrentModel(option, model),
				});
			}
		}
		return items;
	}, [modelOptions, model]);

	// 引擎或项目变化后旧模型可能不属于新目录；清空回落到引擎默认。
	// biome-ignore lint/correctness/useExhaustiveDependencies: 任一发送目标变化都应恢复默认模型
	useEffect(() => {
		setModel(null);
	}, [effectiveEngine, nodeID, projectKey, projectDirectory]);

	const openModelSheet = useCallback(async () => {
		if (!settings?.sessionToken || !nodeID) return;
		setModelSheetOpen(true);
		setModelLoading(true);
		setModelError(null);
		setModelOptions([]);
		try {
			const catalogResult = await createClient(settings).listNodeModels(
				nodeID,
				effectiveEngine,
				projectDirectory,
			);
			setModelOptions(catalogResult.models);
		} catch (caught) {
			setModelError(caught instanceof Error ? caught.message : "模型列表读取失败");
		} finally {
			setModelLoading(false);
		}
	}, [settings, nodeID, effectiveEngine, projectDirectory]);

	const pickModel = useCallback(
		(key: string) => {
			setModelSheetOpen(false);
			const option = modelOptions.find(
				(candidate) => `${candidate.providerID ?? ""}:${candidate.id}` === key,
			);
			if (option) setModel({ providerID: option.providerID, id: option.id });
		},
		[modelOptions],
	);

	useEffect(() => {
		if (!hasScope) {
			setDraft("");
			return;
		}
		let cancelled = false;
		void store
			.load({ projectKey: scopeProjectKey, nodeID: scopeNodeID })
			.then((value) => {
				if (!cancelled) setDraft(value);
			})
			.catch(() => {
				// 读不到草稿不是致命错误：输入框留空即可。
			});
		return () => {
			cancelled = true;
		};
	}, [store, hasScope, scopeProjectKey, scopeNodeID]);

	const changeText = useCallback(
		(text: string) => {
			setDraft(text);
			if (hasScope) {
				void store.save({ projectKey: scopeProjectKey, nodeID: scopeNodeID }, text).catch(() => {
					// 草稿落盘失败只影响下次恢复，不能阻塞输入。
				});
			}
		},
		[store, hasScope, scopeProjectKey, scopeNodeID],
	);

	const send = useCallback(async () => {
		const raw = draft.trim();
		const command = parseCommand(raw, catalog?.commands ?? []);
		const text = command ? command.rest : raw;
		if (
			!settings ||
			!project ||
			!nodeID ||
			!hasScope ||
			(!command && text === "" && attachments.length === 0)
		)
			return;

		setSending(true);
		try {
			const client = createClient(settings);
			const session = await sendToProject(
				client,
				nodeID,
				projectDirectoryOnNode(project, nodeID),
				text,
				newIdempotencyKey(nodeID, "new"),
				attachments,
				effectiveEngine,
				command?.name,
				model,
				command ? [] : parseSkillMentions(text, catalog?.skills ?? []),
			);
			await store.save({ projectKey: scopeProjectKey, nodeID: scopeNodeID }, "");
			setDraft("");
			setAttachments([]);
			router.push(`/session/${encodeURIComponent(nodeID)}/${encodeURIComponent(session.id)}`);
		} catch (caught) {
			Alert.alert("发送失败", caught instanceof Error ? caught.message : "请稍后重试");
		} finally {
			setSending(false);
		}
	}, [
		settings,
		project,
		nodeID,
		hasScope,
		scopeProjectKey,
		scopeNodeID,
		draft,
		attachments,
		effectiveEngine,
		model,
		catalog,
		store,
	]);

	const pickFiles = useCallback(async () => {
		const picked = await pickAttachments();
		setAttachments((current) => [...current, ...picked]);
	}, []);

	const removeAttachment = useCallback((index: number) => {
		setAttachments((current) => current.filter((_, i) => i !== index));
	}, []);

	const choosePrimary = useCallback(
		(node: string) => {
			setPickerOpen(false);
			void setPrimaryNode(projectKey, node).catch((caught: unknown) => {
				Alert.alert("设置失败", caught instanceof Error ? caught.message : "请稍后重试");
			});
		},
		[projectKey, setPrimaryNode],
	);

	const toggleArchived = useCallback(() => {
		if (!project) return;
		void setProjectArchived(project.key, !project.archived).catch((caught: unknown) => {
			Alert.alert("操作失败", caught instanceof Error ? caught.message : "请稍后重试");
		});
	}, [project, setProjectArchived]);

	if (settingsLoading) {
		return <LoadingScreen text="正在加载项目…" />;
	}

	if (!settings) {
		return (
			<View style={styles.center}>
				<Text style={styles.title}>未连接</Text>
				<Text style={styles.hint}>先在设置里填写控制面地址与令牌。</Text>
				<Pressable style={styles.button} onPress={() => router.push("/settings")}>
					<Text style={styles.buttonText}>打开设置</Text>
				</Pressable>
			</View>
		);
	}

	if (!project) {
		return (
			<View style={styles.center}>
				<Text style={styles.title}>{loading ? "正在加载…" : "项目不存在"}</Text>
				<Text style={styles.hint}>它可能已从所有节点上消失。</Text>
				<Pressable style={styles.button} onPress={() => router.back()}>
					<Text style={styles.buttonText}>返回</Text>
				</Pressable>
			</View>
		);
	}

	const disabledReason =
		nodeID === null
			? onlineProjectNodes.length === 0
				? "节点离线，无法发送"
				: "没有可用节点"
			: undefined;
	const primaryLabel = project.primary_node_id
		? (nodeNameByID[project.primary_node_id] ?? project.primary_node_id)
		: "自动（最近在线）";

	return (
		<View style={styles.screen}>
			<Stack.Screen options={{ title: projectName }} />
			<FlatList
				style={styles.list}
				contentContainerStyle={styles.listContent}
				data={visibleSessions}
				keyExtractor={(row) => `${row.nodeID}:${row.session.id}`}
				refreshControl={
					<RefreshControl
						refreshing={loading || sidebarLoading || schedules.loading}
						onRefresh={() => {
							refresh();
							refreshSessions();
							schedules.refresh();
						}}
					/>
				}
				ListHeaderComponent={
					<View style={styles.header}>
						<Text style={styles.meta}>{projectDirectoryOnNode(project, nodeID ?? "")}</Text>
						<View style={styles.actionRow}>
							<Pressable
								accessibilityRole="button"
								style={styles.filesLink}
								onPress={() => router.push(filesRoute(project.key))}
							>
								<Text style={styles.filesText}>浏览文件 ›</Text>
							</Pressable>
							<View style={styles.archiveRow}>
								{project.archived ? <Text style={styles.archivedBadge}>已归档</Text> : null}
								<Pressable
									accessibilityRole="button"
									accessibilityLabel={project.archived ? "取消归档项目" : "归档项目"}
									hitSlop={8}
									onPress={toggleArchived}
								>
									<Text style={styles.archiveAction}>{project.archived ? "取消归档" : "归档"}</Text>
								</Pressable>
							</View>
						</View>
						<View style={styles.filterRow}>
							<Pressable style={styles.primary} onPress={() => setPickerOpen(true)}>
								<Text style={styles.primaryText}>主节点：{primaryLabel} ▾</Text>
							</Pressable>
							{project.nodes.length > 1 ? (
								<Pressable style={styles.nodeFilter} onPress={() => setNodeSheetOpen(true)}>
									<Text style={styles.nodeFilterText}>
										节点：
										{activeSessionNodeID
											? (nodeNameByID[activeSessionNodeID] ?? activeSessionNodeID)
											: "全部节点"}{" "}
										▾
									</Text>
								</Pressable>
							) : null}
						</View>
						<SchedulePanel
							projectKey={project.key}
							archived={Boolean(project.archived)}
							schedules={schedules}
							onlineOf={scheduleOnline}
							onOpenSession={openScheduleSession}
						/>
						{onlineProjectNodes.length === 0 ? (
							<Text style={styles.warn}>节点离线，会话列表不可读</Text>
						) : null}
						{error ? <Text style={styles.error}>{error}</Text> : null}
					</View>
				}
				renderItem={({ item }) => {
					const archived = isMarkedArchived(item.nodeID, item.session.id);
					return (
						<SessionRow
							nodeID={item.nodeID}
							session={item.session}
							nodeName={nodeNameByID[item.nodeID]}
							nodeColor={nodeColorByID[item.nodeID]}
							state={sessionState(item.nodeID, item.session.id)}
							archived={archived}
							onToggleArchived={() => void setArchived(item.nodeID, item.session.id, !archived)}
						/>
					);
				}}
				ListEmptyComponent={
					<View style={styles.empty}>
						<Text style={styles.hint}>
							{sidebarLoading
								? "正在加载会话…"
								: onlineProjectNodes.length === 0
									? "节点离线，暂时读不到会话。"
									: activeSessionNodeID
										? "该节点还没有会话。"
										: "还没有会话，在下方输入即可开始。"}
						</Text>
					</View>
				}
			/>

			<GlobalComposer
				target={
					nodeID
						? {
								projectKey: project.key,
								projectName: projectDisplayName(project),
								nodeID,
								showNode: false,
							}
						: null
				}
				disabledReason={disabledReason}
				value={draft}
				onChangeText={changeText}
				onSend={send}
				sending={sending}
				attachments={attachments}
				onPickAttachments={() => void pickFiles()}
				onRemoveAttachment={removeAttachment}
				engineLabel={engineOptions.length > 1 ? engineLabel(effectiveEngine) : undefined}
				onPickEngine={() => setEngineSheetOpen(true)}
				modelLabel={hasModelSelection(targetNode) ? modelLabel : undefined}
				onPickModel={hasModelSelection(targetNode) ? () => void openModelSheet() : undefined}
				catalog={catalog}
			/>

			<OptionSheet
				visible={engineSheetOpen}
				title="选择引擎"
				items={engineOptions.map((option) => ({
					key: option,
					label: engineLabel(option),
					selected: option === effectiveEngine,
				}))}
				onSelect={(key) => {
					setEngineSheetOpen(false);
					setEngine(key as Engine);
				}}
				onClose={() => setEngineSheetOpen(false)}
			/>

			<OptionSheet
				visible={modelSheetOpen}
				title="选择模型"
				subtitle={
					modelLoading
						? "正在读取模型列表…"
						: (modelError ?? `${engineLabel(effectiveEngine)} · 实时读取节点配置`)
				}
				items={modelItems}
				emptyText={modelLoading ? "正在读取模型列表…" : (modelError ?? "该引擎没有可用模型")}
				onSelect={pickModel}
				onClose={() => setModelSheetOpen(false)}
			/>

			<OptionSheet
				visible={nodeSheetOpen}
				title="按节点筛选会话"
				items={[
					{ key: "", label: "全部节点", selected: activeSessionNodeID === null },
					...project.nodes.map((node) => ({
						key: node.node_id,
						label: nodeNameByID[node.node_id] ?? node.node_id,
						status: node.online ? "在线" : "离线",
						selected: activeSessionNodeID === node.node_id,
					})),
				]}
				onSelect={(key) => {
					setNodeSheetOpen(false);
					setSessionNodeID(key || null);
				}}
				onClose={() => setNodeSheetOpen(false)}
			/>

			<Modal
				transparent
				visible={pickerOpen}
				animationType="fade"
				onRequestClose={() => setPickerOpen(false)}
			>
				<Pressable style={styles.backdrop} onPress={() => setPickerOpen(false)}>
					<View style={styles.sheet}>
						<Text style={styles.sheetTitle}>选择主节点</Text>
						{project.nodes.map((node) => (
							<Pressable
								key={node.node_id}
								style={styles.sheetItem}
								onPress={() => choosePrimary(node.node_id)}
							>
								<Text style={styles.sheetLabel}>{nodeNameByID[node.node_id] ?? node.node_id}</Text>
								<Text style={node.online ? styles.online : styles.offline}>
									{node.online ? "在线" : "离线"}
								</Text>
							</Pressable>
						))}
					</View>
				</Pressable>
			</Modal>
		</View>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		screen: { flex: 1, backgroundColor: colors.background },
		list: { flex: 1 },
		listContent: { padding: 16, gap: 8, flexGrow: 1 },
		header: { gap: 4, marginBottom: 8 },
		center: { flex: 1, alignItems: "center", justifyContent: "center", padding: 24, gap: 8 },
		empty: { paddingVertical: 32, alignItems: "center" },
		title: { fontSize: 20, fontWeight: "700", color: colors.text },
		meta: { fontSize: 12, color: colors.textSecondary },
		actionRow: { flexDirection: "row", alignItems: "center", justifyContent: "space-between" },
		filesLink: { alignSelf: "flex-start", paddingVertical: 2 },
		filesText: { fontSize: 13, color: colors.accent },
		archiveRow: { flexDirection: "row", alignItems: "center", gap: 8 },
		archivedBadge: {
			fontSize: 11,
			color: colors.textSecondary,
			borderWidth: 1,
			borderColor: colors.border,
			borderRadius: 6,
			paddingHorizontal: 5,
			paddingVertical: 1,
		},
		archiveAction: { fontSize: 13, color: colors.accent },
		hint: { color: colors.textSecondary, textAlign: "center" },
		warn: { fontSize: 12, color: colors.warning },
		error: { fontSize: 12, color: colors.danger },
		primary: { alignSelf: "flex-start", paddingVertical: 2 },
		primaryText: { fontSize: 13, color: colors.textStrong },
		filterRow: { flexDirection: "row", flexWrap: "wrap", alignItems: "center", gap: 12 },
		nodeFilter: { paddingVertical: 2 },
		nodeFilterText: { fontSize: 13, color: colors.textSecondary },
		button: {
			marginTop: 8,
			backgroundColor: colors.action,
			borderRadius: 8,
			paddingHorizontal: 16,
			paddingVertical: 10,
		},
		buttonText: { color: colors.actionText, fontWeight: "600" },
		backdrop: { flex: 1, backgroundColor: colors.modalBackdrop, justifyContent: "flex-end" },
		sheet: {
			backgroundColor: colors.surface,
			borderTopLeftRadius: 16,
			borderTopRightRadius: 16,
			padding: 16,
			gap: 8,
		},
		sheetTitle: { fontSize: 16, fontWeight: "600", marginBottom: 4, color: colors.text },
		sheetItem: {
			flexDirection: "row",
			justifyContent: "space-between",
			paddingVertical: 12,
			borderBottomWidth: 1,
			borderBottomColor: colors.borderSubtle,
		},
		sheetLabel: { fontSize: 15, color: colors.text },
		online: { color: colors.success, fontSize: 12 },
		offline: { color: colors.offline, fontSize: 12 },
	});
}
