import {
	attachmentNote,
	forkBeforeAt,
	isTurnFinal,
	type ModelOption,
	type ModelRef,
	type PendingPermission,
	parseCommand,
	parseSkillMentions,
	runningTurnStartedAt,
	type Session,
	type UsageSessionDetail,
} from "@lework/api";
import { router, useFocusEffect, useLocalSearchParams } from "expo-router";
import {
	type ComponentRef,
	Fragment,
	useCallback,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import {
	FlatList,
	Modal,
	Pressable,
	RefreshControl,
	ScrollView,
	StyleSheet,
	Text,
	TextInput,
	View,
} from "react-native";

import { createClient } from "../../../src/api/client";
import {
	type PickedAttachment,
	pickAttachments,
	uploadAttachments,
} from "../../../src/composer/attachments";
import { sessionRoute, usageSessionRoute } from "../../../src/config";
import { nodeColorSwatch } from "../../../src/nodes/colors";
import {
	findProjectForSession,
	nodeCanFork,
	projectDirectoryOnNode,
} from "../../../src/projects/model";
import {
	engineLabel,
	hasAlwaysApproval,
	hasModelSelection,
	sessionEngine,
} from "../../../src/session/engine";
import { FormCard } from "../../../src/session/form-card";
import { MessageRow } from "../../../src/session/message-row";
import { sessionRows } from "../../../src/session/messages";
import { groupModels, isCurrentModel } from "../../../src/session/model";
import { ProcessSummaryRow } from "../../../src/session/process-summary-row";
import { runSend } from "../../../src/session/send-flow";
import { statusColor, statusTone } from "../../../src/session/status";
import { SessionStatusIcon } from "../../../src/session/status-icon";
import { keepVisibleContent, useAutoFollow } from "../../../src/session/use-auto-follow";
import { useSession } from "../../../src/session/use-session";
import {
	selectNodeSessions,
	selectSiblingSessions,
	sortSessionsByActivity,
} from "../../../src/sessions/select";
import { formatRelativeTime } from "../../../src/sidebar/model";
import { useCatalog } from "../../../src/skills/use-catalog";
import type { Theme } from "../../../src/theme/theme";
import { useThemePreference } from "../../../src/theme/theme-context";
import { useTheme, useThemedStyles } from "../../../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../../../src/ui/app-shell-context";
import { ArchiveMark } from "../../../src/ui/archive-mark";
import { GlobalComposer } from "../../../src/ui/global-composer";
import { LiveDuration } from "../../../src/ui/live-duration";
import { BrandSpinner, LoadingScreen } from "../../../src/ui/loading";
import { OptionSheet, type OptionSheetItem } from "../../../src/ui/option-sheet";
import { RowSweep } from "../../../src/ui/row-sweep";
import { ScreenTopBar } from "../../../src/ui/top-bar";
import {
	formatCosts,
	formatDuration,
	formatTokens,
	totalInputTokens,
} from "../../../src/usage/format";

function param(value: string | string[] | undefined): string {
	return Array.isArray(value) ? (value[0] ?? "") : (value ?? "");
}

// 消息之间留固定间隔；规则和子代理页一致，两处消息流的行距才一样。
function MessageSeparator() {
	return <View style={{ height: 12 }} />;
}

function ApprovalCard({
	permission,
	allowAlways,
	onReply,
}: {
	permission: PendingPermission;
	allowAlways: boolean;
	onReply: (decision: "once" | "always" | "reject", message?: string) => Promise<void>;
}) {
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	const [rejecting, setRejecting] = useState(false);
	const [reason, setReason] = useState("");
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState<string | null>(null);

	const respond = async (decision: "once" | "always" | "reject") => {
		setBusy(true);
		setError(null);
		try {
			await onReply(decision, decision === "reject" ? reason.trim() || undefined : undefined);
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "failed to reply");
		} finally {
			setBusy(false);
		}
	};

	return (
		<View style={styles.approval}>
			<Text style={styles.approvalTitle}>Approval required</Text>
			<Text style={styles.approvalAction}>{permission.action || permission.id}</Text>
			{permission.message ? <Text style={styles.approvalMessage}>{permission.message}</Text> : null}
			{permission.resources.length > 0 ? (
				<View style={styles.resources}>
					{permission.resources.slice(0, 6).map((resource) => (
						<Text key={resource} style={styles.resource} numberOfLines={2}>
							{resource}
						</Text>
					))}
				</View>
			) : null}

			{rejecting ? (
				<TextInput
					style={styles.input}
					value={reason}
					onChangeText={setReason}
					placeholder="Reason (optional)"
					placeholderTextColor={theme.colors.placeholder}
					selectionColor={theme.colors.accent}
					editable={!busy}
				/>
			) : null}

			{error ? <Text style={styles.error}>{error}</Text> : null}

			<View style={styles.approvalButtons}>
				<Pressable
					style={[styles.primaryButton, busy && styles.disabled]}
					disabled={busy}
					onPress={() => void respond("once")}
				>
					<Text style={styles.primaryButtonText}>Allow once</Text>
				</Pressable>
				{allowAlways ? (
					<Pressable
						style={[styles.secondaryButton, busy && styles.disabled]}
						disabled={busy}
						onPress={() => void respond("always")}
					>
						<Text style={styles.secondaryButtonText}>Always</Text>
					</Pressable>
				) : null}
				<Pressable
					style={[styles.rejectButton, busy && styles.disabled]}
					disabled={busy}
					onPress={() => {
						if (rejecting) {
							void respond("reject");
						} else {
							setRejecting(true);
						}
					}}
				>
					<Text style={styles.rejectButtonText}>{rejecting ? "Reject" : "Reject…"}</Text>
				</Pressable>
			</View>
		</View>
	);
}

function SessionSwitcher({
	sessions,
	currentID,
	archivedOf,
	loading,
	onPick,
	onToggleArchived,
	onClose,
}: {
	sessions: Session[];
	currentID: string;
	archivedOf: (session: Session) => boolean;
	loading: boolean;
	onPick: (id: string) => void;
	onToggleArchived: (id: string) => void;
	onClose: () => void;
}) {
	const styles = useThemedStyles(createStyles);

	return (
		<Pressable style={styles.backdrop} onPress={onClose}>
			<View style={styles.sheet}>
				<Text style={styles.sheetTitle}>切换会话</Text>
				<FlatList
					data={sessions}
					keyExtractor={(item) => item.id}
					renderItem={({ item }) => {
						const archived = archivedOf(item);
						return (
							<View style={styles.sheetItem}>
								<Pressable style={styles.sheetBody} onPress={() => onPick(item.id)}>
									<Text
										style={[
											styles.sheetLabel,
											item.id === currentID && styles.sheetLabelActive,
											archived && styles.sheetLabelArchived,
										]}
										numberOfLines={1}
									>
										{item.title || item.id}
									</Text>
									<Text style={styles.sheetTime}>{formatRelativeTime(item.updatedAt)}</Text>
								</Pressable>
								<Pressable
									accessibilityRole="button"
									accessibilityLabel={archived ? "取消归档" : "归档会话"}
									accessibilityState={{ selected: archived }}
									hitSlop={4}
									style={styles.sheetArchive}
									onPress={() => onToggleArchived(item.id)}
								>
									<ArchiveMark archived={archived} />
								</Pressable>
							</View>
						);
					}}
					ListEmptyComponent={
						loading ? (
							<BrandSpinner size={20} style={styles.sheetLoading} />
						) : (
							<Text style={styles.hint}>这个项目下还没有会话</Text>
						)
					}
				/>
			</View>
		</Pressable>
	);
}

export default function SessionScreen() {
	const params = useLocalSearchParams<{ node: string; id: string; form?: string }>();
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	const { preferences } = useThemePreference();
	const nodeID = param(params.node);
	const sessionID = param(params.id);
	const deepForm = param(params.form);

	const {
		settings,
		settingsLoading,
		projects,
		overviewNodes,
		sessionState,
		markRead,
		recentSessions,
		sidebarLoading,
		refreshSessions,
	} = useAppShell();
	const {
		messages,
		permissions,
		forms,
		loading,
		error,
		refresh,
		reply,
		replyForm,
		cancelForm,
		send,
		queue,
		enqueue,
		cancelQueued,
		sendQueuedNow,
		interrupt,
		sending,
		notFound,
		state: localState,
		hasNewBelow,
		following,
		setFollowing,
		jumpToLatest,
		hasOlder,
		loadingOlder,
		loadOlder,
	} = useSession(settings, nodeID, sessionID);

	// 会话列表来自根布局的事件驱动快照：页面不再自拉，标题与兄弟会话永远
	// 和侧栏一致。
	const nodeSessions = useMemo(
		() => selectNodeSessions(recentSessions, nodeID),
		[recentSessions, nodeID],
	);
	const current = useMemo(
		() => nodeSessions.find((session) => session.id === sessionID) ?? null,
		[nodeSessions, sessionID],
	);
	// dsh/pi 审批不提供 always；按会话引擎裁剪按钮。
	const allowAlways = hasAlwaysApproval(sessionEngine(current ?? {}));
	const project = useMemo(
		() => (current ? findProjectForSession(current, projects.projects, nodeID) : null),
		[current, projects.projects, nodeID],
	);
	const title = current?.title || "会话";
	useScreenTitle(title);
	const archived = projects.isMarkedArchived(nodeID, sessionID);

	// 会话用量是派生读数：采集器可能比消息晚几秒落库，idle 后再补拉一次；
	// 尚未采集（新会话）时隐藏整行，不冒充 0。
	const [usage, setUsage] = useState<UsageSessionDetail | null>(null);
	const usageClient = useMemo(() => (settings ? createClient(settings) : null), [settings]);
	useEffect(() => {
		if (!usageClient || !nodeID || !sessionID) {
			setUsage(null);
			return;
		}
		let cancelled = false;
		const load = () => {
			usageClient
				.getUsageSession(nodeID, sessionID)
				.then((body) => {
					if (!cancelled) setUsage(body);
				})
				.catch(() => {
					if (!cancelled) setUsage(null);
				});
		};
		load();
		const timer = localState === "idle" ? setTimeout(load, 4000) : undefined;
		return () => {
			cancelled = true;
			if (timer) clearTimeout(timer);
		};
	}, [usageClient, nodeID, sessionID, localState]);

	// 正文里的相对文件链接按会话目录解析；项目刚聚合出来、会话还没带上目录时，
	// 退回该节点上的检出路径。
	const messageDirectory =
		current?.directory || (project ? projectDirectoryOnNode(project, nodeID) : "");

	// Fork 只在 OpenCode 引擎上出现；节点显式缺 session.fork 时隐藏。
	// 会话在跑时也不放开：边生成边 fork 容易切到半截上下文。
	const canFork =
		!sending &&
		localState !== "running" &&
		localState !== "waiting_permission" &&
		current !== null &&
		sessionEngine(current) === "opencode" &&
		Boolean(projects.nodes.find((item) => item.id === nodeID && nodeCanFork(item)));

	const [forking, setForking] = useState(false);
	const forkAt = useCallback(
		async (before?: string) => {
			if (!settings || forking) return;
			setActionError(null);
			setForking(true);
			try {
				const created = await createClient(settings).forkSession(nodeID, sessionID, before);
				refreshSessions();
				router.push(sessionRoute(nodeID, created.id));
			} catch (caught) {
				setActionError(caught instanceof Error ? caught.message : "分叉失败");
			} finally {
				setForking(false);
			}
		},
		[settings, nodeID, sessionID, refreshSessions, forking],
	);

	const catalogClient = useMemo(() => (settings ? createClient(settings) : null), [settings]);
	const { catalog } = useCatalog(
		catalogClient,
		nodeID,
		current?.directory || undefined,
		Boolean(current) && sessionEngine(current ?? {}) === "opencode",
	);

	// 顶栏圆点标识当前会话属于哪台电脑；颜色只做机器身份，不替代状态。
	const nodeColor = useMemo(
		() => nodeColorSwatch(projects.nodes.find((node) => node.id === nodeID)?.color),
		[projects.nodes, nodeID],
	);

	// overview 命中时以它为准：它是服务端事件投影，本地事件断档后仍能自愈。
	const status = useMemo(() => {
		const fromOverview = sessionState(nodeID, sessionID);
		if (fromOverview) return fromOverview;
		const node = overviewNodes.find((candidate) => candidate.node_id === nodeID);
		if (node && !node.connected) return "offline";
		return localState;
	}, [sessionState, overviewNodes, nodeID, sessionID, localState]);

	// 运行中的累计读数直接在已完成总量上加「本轮已跑」，结束由采集结果接管。
	const liveStart = status === "running" ? runningTurnStartedAt(messages) : 0;

	// 「执行完成」只短暂显示：常驻会把已完成误读成仍在跑。
	const [idleHidden, setIdleHidden] = useState(false);
	useEffect(() => {
		setIdleHidden(false);
		if (status !== "idle") return;
		const timer = setTimeout(() => setIdleHidden(true), 5_000);
		return () => clearTimeout(timer);
	}, [status]);
	const shownStatus = idleHidden ? null : status;
	const tone = statusTone(shownStatus);

	const siblings = useMemo(() => {
		if (!current) return [];
		if (project) {
			const refs = nodeSessions
				.filter(
					(session) =>
						findProjectForSession(session, projects.projects, nodeID)?.key === project.key,
				)
				.map((session) => ({ nodeID, session }));
			return sortSessionsByActivity(refs, (ref) => projects.isArchived(nodeID, ref.session.id)).map(
				(ref) => ref.session,
			);
		}
		// 项目还没聚合出来时退回会话自身的 projectID 与目录，至少不跨项目。
		const key =
			current.projectID === "global"
				? `global:${current.directory ?? ""}`
				: (current.projectID ?? "");
		const canonical = current.directory ?? "";
		if (!key && !canonical) return [current];
		return selectSiblingSessions(nodeSessions, key, canonical, (session) =>
			projects.isArchived(nodeID, session.id),
		);
	}, [current, project, nodeID, nodeSessions, projects.isArchived, projects.projects]);

	const [draft, setDraft] = useState("");
	const [attachments, setAttachments] = useState<PickedAttachment[]>([]);
	const [uploading, setUploading] = useState(false);
	const sendingRef = useRef(false);
	const [actionError, setActionError] = useState<string | null>(null);
	const [switcherOpen, setSwitcherOpen] = useState(false);
	const composerRef = useRef<ComponentRef<typeof TextInput>>(null);

	// 当前模型以服务端会话为准；选择成功后先乐观更新，失败再回退。
	const [localModel, setLocalModel] = useState<ModelRef | null>(null);
	const [modelSheetOpen, setModelSheetOpen] = useState(false);
	const [modelOptions, setModelOptions] = useState<ModelOption[]>([]);
	const [modelLoading, setModelLoading] = useState(false);
	const [modelError, setModelError] = useState<string | null>(null);
	useEffect(() => {
		setLocalModel(current?.model ?? null);
	}, [current?.model]);

	const nodeView = projects.nodes.find((node) => node.id === nodeID) ?? null;
	const modelLabel = localModel
		? (modelOptions.find((option) => isCurrentModel(option, localModel))?.name ?? localModel.id)
		: "默认";
	const modelItems = useMemo<OptionSheetItem[]>(() => {
		const items: OptionSheetItem[] = [];
		for (const grouped of groupModels({ models: modelOptions })) {
			for (const option of grouped.models) {
				items.push({
					key: `${option.providerID ?? ""}:${option.id}`,
					label: option.name || option.id,
					detail: option.providerID,
					group: grouped.group,
					selected: isCurrentModel(option, localModel),
				});
			}
		}
		return items;
	}, [modelOptions, localModel]);

	const openModelSheet = useCallback(async () => {
		if (!settings || !current) return;
		setModelSheetOpen(true);
		setModelLoading(true);
		setModelError(null);
		setModelOptions([]);
		try {
			const catalog = await createClient(settings).listNodeModels(
				nodeID,
				sessionEngine(current),
				current.directory ?? messageDirectory,
			);
			setModelOptions(catalog.models);
		} catch (caught) {
			setModelError(caught instanceof Error ? caught.message : "模型列表读取失败");
		} finally {
			setModelLoading(false);
		}
	}, [settings, current, nodeID, messageDirectory]);

	const pickModel = useCallback(
		async (key: string) => {
			setModelSheetOpen(false);
			const option = modelOptions.find(
				(candidate) => `${candidate.providerID ?? ""}:${candidate.id}` === key,
			);
			if (!option || !settings || !current) return;
			const ref: ModelRef = { providerID: option.providerID, id: option.id };
			setLocalModel(ref);
			try {
				await createClient(settings).selectSessionModel(nodeID, sessionID, ref);
			} catch (caught) {
				setLocalModel(current.model ?? null);
				setActionError(caught instanceof Error ? caught.message : "切换模型失败");
			}
		},
		[modelOptions, settings, current, nodeID, sessionID],
	);

	// 打开会话即把光标放进输入框：平板接了键盘时，用户直接敲字应该落在输入框，
	// 而不是丢在页面上。延迟一拍等导航转场结束，否则聚焦会被转场吞掉。
	// 依赖 settings/sessionID：冷启动时输入框晚于页面挂载、切会话也不重新聚焦。
	useFocusEffect(
		// biome-ignore lint/correctness/useExhaustiveDependencies: 切会话或设置就绪后需要重新聚焦
		useCallback(() => {
			const timer = setTimeout(() => composerRef.current?.focus(), 60);
			return () => clearTimeout(timer);
		}, [nodeID, sessionID, settings]),
	);

	// 被隐藏的工具/思考不再逐条留空行，连续的一段折成一行计数（原生 OpenCode 的做法）。
	const rows = useMemo(() => sessionRows(messages, preferences), [messages, preferences]);

	// 已读水位只在「贴底且内容有更新」时推进，并且节流 5s：
	// 流式文本每几毫秒就变一次，每次都写 keystore 既费电又没必要。
	const lastMarkedAt = useRef(0);
	const markReadNow = useCallback(() => {
		const now = Date.now();
		if (now - lastMarkedAt.current < 5_000) return;
		lastMarkedAt.current = now;
		markRead(nodeID, sessionID, now);
	}, [markRead, nodeID, sessionID]);

	// 贴底跟随统一交给 useAutoFollow：用真实内容高度定位，只认手指滚动，
	// 避免 FlatList 的估算末尾在流式期间把消息流来回拽动。
	const {
		listRef,
		handlers: listHandlers,
		follow: followLatest,
		reset: resetFollow,
		farFromBottom,
	} = useAutoFollow({
		following,
		setFollowing,
		// 用户自己滚回底部也算看完当前内容，水位继续前进。
		onAtBottom: markReadNow,
		// 滚到顶部附近自动续载更早历史；顶部按钮保留为加载失败时的备选。
		onNearTop: () => {
			if (hasOlder) void loadOlder();
		},
	});

	// 从通知带 ?form= 进来时停在底部：待处理卡片就在输入框上方，不再把会话拽回顶部。
	// 用 ref 去重，避免 resync/刷新把已经往上翻历史的人再次拽回底部。
	const deepFormHandled = useRef<string | null>(null);
	useEffect(() => {
		if (!deepForm || loading || deepFormHandled.current === deepForm) return;
		deepFormHandled.current = deepForm;
		followLatest();
	}, [deepForm, loading, followLatest]);

	// messages 的变化也包括「列表长度不变但文本被增量替换」，只看长度会漏掉
	// 流式推进；这里的依赖是故意多出来的。
	// biome-ignore lint/correctness/useExhaustiveDependencies: 需要响应文本内容变化
	useEffect(() => {
		if (loading || rows.length === 0 || !following) return;
		markReadNow();
	}, [loading, rows.length, messages, following, markReadNow]);

	// biome-ignore lint/correctness/useExhaustiveDependencies: 切换会话时要重置跟随，而不是等 ref 变化
	useEffect(() => {
		resetFollow();
	}, [nodeID, sessionID, resetFollow]);

	const submit = async (mode: "send" | "queue" = "send") => {
		const text = draft.trim();
		if ((text === "" && attachments.length === 0) || sendingRef.current) return;
		const command = parseCommand(text, catalog?.commands ?? []);
		const body = command ? command.rest : text;
		const skills = command ? [] : parseSkillMentions(body, catalog?.skills ?? []);
		setActionError(null);
		// 上传期间同步锁住发送按钮，避免重复点击把同一份附件传两遍。
		sendingRef.current = true;
		setUploading(true);
		// 立即发送后回到最新一条，即使刚才正在往上翻历史；排队消息等发送时再跟随。
		if (mode === "send") followLatest();
		try {
			let outgoing = body;
			if (attachments.length > 0) {
				if (!settings) throw new Error("未连接");
				if (!messageDirectory) throw new Error("会话没有工作目录");
				const paths = await uploadAttachments(
					createClient(settings),
					nodeID,
					messageDirectory,
					attachments,
				);
				outgoing = body + attachmentNote(paths);
			}
			await runSend(
				async () => {
					if (mode === "queue") {
						await enqueue({
							text: outgoing,
							...(command ? { command_name: command.name } : {}),
							...(command || skills.length === 0 ? {} : { skills }),
							...(messageDirectory ? { directory: messageDirectory } : {}),
						});
						return;
					}
					await send(outgoing, command?.name, skills);
				},
				() => {
					setDraft("");
					setAttachments([]);
				},
			);
			// 主动发言说明会话还活着，发送成功后才取消归档；发送失败会在上面抛错。
			if (projects.isMarkedArchived(nodeID, sessionID)) {
				await projects.setArchived(nodeID, sessionID, false);
			}
		} catch (caught) {
			setActionError(caught instanceof Error ? caught.message : "failed to send");
		} finally {
			sendingRef.current = false;
			setUploading(false);
		}
	};

	const cancelQueuedItem = async (id: string) => {
		setActionError(null);
		try {
			await cancelQueued(id);
		} catch (caught) {
			setActionError(caught instanceof Error ? caught.message : "取消失败");
		}
	};

	const sendQueuedItem = async (id: string) => {
		setActionError(null);
		try {
			await sendQueuedNow(id);
			followLatest();
		} catch (caught) {
			setActionError(caught instanceof Error ? caught.message : "发送失败");
		}
	};

	const pickFiles = async () => {
		const picked = await pickAttachments();
		setAttachments((current) => [...current, ...picked]);
	};

	const removeAttachment = (index: number) => {
		setAttachments((current) => current.filter((_, i) => i !== index));
	};

	const stop = async () => {
		setActionError(null);
		try {
			await interrupt();
		} catch (caught) {
			setActionError(caught instanceof Error ? caught.message : "failed to interrupt");
		}
	};

	if (settingsLoading) {
		return <LoadingScreen text="正在打开会话…" />;
	}

	if (!settings) {
		return (
			<View style={styles.center}>
				<Text style={styles.title}>Not connected</Text>
				<Text style={styles.hint}>Configure the control plane in Settings first.</Text>
				<Pressable style={styles.primaryButton} onPress={() => router.push("/settings")}>
					<Text style={styles.primaryButtonText}>Open settings</Text>
				</Pressable>
			</View>
		);
	}

	if (notFound) {
		return (
			<View style={styles.center}>
				<Text style={styles.title}>会话不存在</Text>
				<Text style={styles.hint}>它可能已被删除，或这条深链已经过期。</Text>
				<Pressable style={styles.primaryButton} onPress={() => router.replace("/pending")}>
					<Text style={styles.primaryButtonText}>去待处理</Text>
				</Pressable>
				<Pressable style={styles.secondaryButton} onPress={() => router.replace("/")}>
					<Text style={styles.secondaryButtonText}>回首页</Text>
				</Pressable>
			</View>
		);
	}

	return (
		<View style={styles.screen}>
			<ScreenTopBar
				title={title}
				onTitlePress={() => setSwitcherOpen(true)}
				sweep={<RowSweep state={shownStatus} color={nodeColor} />}
				status={
					<View style={styles.topStatus}>
						{current ? (
							<Text style={styles.engineText}>{engineLabel(sessionEngine(current))}</Text>
						) : null}
						{nodeColor ? <View style={[styles.nodeDot, { backgroundColor: nodeColor }]} /> : null}
						<SessionStatusIcon state={shownStatus} color={statusColor(theme, tone)} size={15} />
					</View>
				}
				extra={
					<>
						<Pressable
							accessibilityRole="button"
							accessibilityLabel={archived ? "取消归档" : "归档会话"}
							accessibilityState={{ selected: archived }}
							hitSlop={4}
							style={styles.archiveButton}
							onPress={() => void projects.setArchived(nodeID, sessionID, !archived)}
						>
							<ArchiveMark archived={archived} />
						</Pressable>
						<Pressable style={styles.stopButton} onPress={() => void stop()}>
							<Text style={styles.stopText}>停止</Text>
						</Pressable>
					</>
				}
			/>

			{usage ? (
				<Pressable
					accessibilityRole="button"
					accessibilityLabel="查看会话用量明细"
					onPress={() => router.push(usageSessionRoute(nodeID, sessionID))}
					style={styles.usageStrip}
				>
					<Text style={styles.usageText} numberOfLines={1}>
						{usage.totals.turns} 轮 · 累计{" "}
						{liveStart > 0 ? (
							<LiveDuration baseMs={usage.totals.runtime_ms} startedAt={liveStart} />
						) : (
							formatDuration(usage.totals.runtime_ms)
						)}
						{usage.session.tokens_known
							? ` · ${formatTokens(
									totalInputTokens(
										usage.totals.input_tokens,
										usage.totals.cache_read_tokens,
										usage.totals.cache_write_tokens,
									) + usage.totals.output_tokens,
								)} tokens`
							: ""}
						{usage.session.cost_known ? ` · ${formatCosts(usage.totals.costs)}` : ""}
					</Text>
					<Text style={styles.usageChevron}>›</Text>
				</Pressable>
			) : null}

			{error ? <Text style={styles.error}>{error}</Text> : null}
			{actionError ? <Text style={styles.error}>{actionError}</Text> : null}

			<View style={styles.messagesWrap}>
				{/*
				 * 不用 FlatList：没有 getItemLayout 时它按「已测量行的平均高度」估算
				 * 没渲染的行生成 spacer，流式输出一涨平均高度就漂，spacer 成倍伸缩，
				 * 内容被顶上顶下、下一帧再滚回来，就是执行中来回跳的来源。移动端
				 * 本来只取最新一页（≤200 条），整页挂出来反而没有估算。
				 */}
				<ScrollView
					ref={listRef}
					style={styles.messages}
					contentContainerStyle={styles.messagesContent}
					refreshControl={<RefreshControl refreshing={loading} onRefresh={refresh} />}
					maintainVisibleContentPosition={keepVisibleContent}
					// 表单卡里有输入框；默认的 never 会吞掉「键盘弹起后第一次点选项」。
					keyboardShouldPersistTaps="handled"
					{...listHandlers}
					scrollEventThrottle={16}
				>
					{hasOlder ? (
						<Pressable
							style={styles.loadOlder}
							accessibilityRole="button"
							accessibilityLabel="加载更早"
							disabled={loadingOlder}
							onPress={() => void loadOlder()}
						>
							<Text style={styles.loadOlderText}>
								{loadingOlder ? "加载中…" : "加载更早"}
							</Text>
						</Pressable>
					) : null}
					{rows.length === 0 ? (
						loading ? null : (
							<View style={styles.center}>
								<Text style={styles.hint}>No messages yet.</Text>
							</View>
						)
					) : (
						rows.map((row, index) => (
							<Fragment key={row.kind === "process" ? row.id : row.message.id}>
								{index > 0 ? <MessageSeparator /> : null}
								{row.kind === "process" ? (
									<ProcessSummaryRow label={row.label} />
								) : (
									<MessageRow
										message={row.message}
										isLastMessage={index === rows.length - 1}
										nodeID={nodeID}
										sessionID={sessionID}
										directory={messageDirectory}
										canFork={canFork && isTurnFinal(row.message)}
										onFork={() => void forkAt(forkBeforeAt(messages, row.index))}
									/>
								)}
							</Fragment>
						))
					)}

					{forms.length + permissions.length > 0 ? (
						<View style={styles.approvals}>
							{forms.map((form) => (
								<FormCard
									key={form.id}
									form={form}
									onSubmit={(answer) => replyForm(form.id, answer)}
									onCancel={() => cancelForm(form.id)}
								/>
							))}
							{permissions.map((permission) => (
								<ApprovalCard
									key={permission.id}
									permission={permission}
									allowAlways={allowAlways}
									onReply={(decision, message) => reply(permission.id, decision, message)}
								/>
							))}
						</View>
					) : null}
				</ScrollView>

				{hasNewBelow || farFromBottom ? (
					<View style={styles.newContentWrap} pointerEvents="box-none">
						<Pressable
							style={styles.newContent}
							onPress={() => {
								jumpToLatest();
								followLatest();
							}}
						>
							<Text style={styles.newContentText}>{hasNewBelow ? "有新内容 ·" : "回到底部"}</Text>
						</Pressable>
					</View>
				) : null}
			</View>

			{forms.length + permissions.length > 0 ? (
				<View style={styles.pendingWrap}>
					<Pressable
						accessibilityRole="button"
						onPress={() => {
							jumpToLatest();
							followLatest();
						}}
					>
						<Text style={styles.pendingBarText}>
							有待处理 · {forms.length + permissions.length}
						</Text>
					</Pressable>
				</View>
			) : null}

			{queue.length > 0 ? (
				<View style={styles.queueWrap}>
					<Text style={styles.queueTitle}>排队消息 · {queue.length}</Text>
					{queue.map((item, index) => {
						const statusLabel =
							item.status === "sending"
								? "发送中"
								: item.status === "paused"
									? "已暂停"
									: item.status === "failed"
										? "发送失败"
										: item.status === "pending"
											? "等待上一轮结束"
											: item.status;
						const canSendNow =
							index === 0 && (item.status === "paused" || item.status === "failed");
						const canCancel = item.status !== "sending";
						return (
							<View key={item.id} style={styles.queueItem}>
								<View style={styles.queueBody}>
									<Text style={styles.queueText} numberOfLines={2}>
										{item.command_name ? `/${item.command_name} ` : ""}
										{item.text}
									</Text>
									<Text style={styles.queueMeta}>
										{statusLabel}
										{item.error ? ` · ${item.error}` : ""}
									</Text>
								</View>
								{canSendNow ? (
									<Pressable
										style={styles.queueAction}
										onPress={() => void sendQueuedItem(item.id)}
										accessibilityLabel="发送排队消息"
									>
										<Text style={styles.queueActionText}>发送</Text>
									</Pressable>
								) : null}
								{canCancel ? (
									<Pressable
										style={styles.queueAction}
										onPress={() => void cancelQueuedItem(item.id)}
										accessibilityLabel="取消排队消息"
									>
										<Text style={styles.queueCancelText}>取消</Text>
									</Pressable>
								) : null}
							</View>
						);
					})}
				</View>
			) : null}

			<GlobalComposer
				inputRef={composerRef}
				target={{
					projectKey: project?.key ?? `${nodeID}:${sessionID}`,
					projectName: title,
					nodeID,
					showNode: false,
				}}
				showChip={false}
				value={draft}
				onChangeText={setDraft}
				onSend={() => submit("send")}
				onQueueSend={() => submit("queue")}
				busy={status === "running" || status === "waiting_permission"}
				sending={sending || uploading}
				attachments={attachments}
				onPickAttachments={() => void pickFiles()}
				onRemoveAttachment={removeAttachment}
				modelLabel={hasModelSelection(nodeView) ? modelLabel : undefined}
				onPickModel={hasModelSelection(nodeView) ? () => void openModelSheet() : undefined}
				catalog={catalog}
			/>

			<OptionSheet
				visible={modelSheetOpen}
				title="选择模型"
				subtitle={
					modelLoading
						? "正在读取模型列表…"
						: (modelError ??
							(["codex", "pi"].includes(sessionEngine(current ?? {}))
								? `${engineLabel(sessionEngine(current ?? {}))} · 下一轮生效`
								: `${engineLabel(sessionEngine(current ?? {}))} · 实时读取节点配置`))
				}
				items={modelItems}
				emptyText={modelLoading ? "正在读取模型列表…" : (modelError ?? "该引擎没有可用模型")}
				onSelect={(key) => void pickModel(key)}
				onClose={() => setModelSheetOpen(false)}
			/>

			<Modal
				transparent
				visible={switcherOpen}
				animationType="fade"
				onRequestClose={() => setSwitcherOpen(false)}
			>
				<SessionSwitcher
					sessions={siblings}
					currentID={sessionID}
					archivedOf={(session) => projects.isMarkedArchived(nodeID, session.id)}
					loading={sidebarLoading}
					onPick={(id) => {
						setSwitcherOpen(false);
						if (id !== sessionID) router.replace(sessionRoute(nodeID, id));
					}}
					onToggleArchived={(id) =>
						void projects.setArchived(nodeID, id, !projects.isMarkedArchived(nodeID, id))
					}
					onClose={() => setSwitcherOpen(false)}
				/>
			</Modal>
		</View>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		screen: { flex: 1, backgroundColor: colors.background },
		topStatus: { flexDirection: "row", alignItems: "center", gap: 5 },
		engineText: { fontSize: 11, color: colors.textMuted },
		nodeDot: { width: 8, height: 8, borderRadius: 4 },
		center: { flex: 1, alignItems: "center", justifyContent: "center", padding: 24, gap: 8 },
		title: { fontSize: 18, fontWeight: "600", color: colors.text },
		hint: { color: colors.textSecondary, textAlign: "center" },
		error: { color: colors.danger, paddingHorizontal: 16, paddingTop: 8 },
		stopButton: { paddingHorizontal: 6, paddingVertical: 6 },
		archiveButton: {
			minWidth: 36,
			minHeight: 36,
			alignItems: "center",
			justifyContent: "center",
		},
		stopText: { fontSize: 13, color: colors.textSecondary },
		messagesWrap: { flex: 1 },
		usageStrip: {
			flexDirection: "row",
			alignItems: "center",
			gap: 6,
			paddingHorizontal: 16,
			paddingVertical: 6,
			borderBottomWidth: 1,
			borderBottomColor: colors.borderSubtle,
			backgroundColor: colors.surfaceSubtle,
		},
		usageText: { flex: 1, fontSize: 12, color: colors.textSecondary },
		usageChevron: { fontSize: 14, color: colors.textMuted },
		messages: { flex: 1 },
		messagesContent: { flexGrow: 1, justifyContent: "flex-end", padding: 16 },
		loadOlder: {
			alignSelf: "center",
			paddingHorizontal: 12,
			paddingVertical: 6,
			marginBottom: 8,
		},
		loadOlderText: { fontSize: 12, color: colors.textSecondary },
		newContentWrap: { position: "absolute", left: 0, right: 0, bottom: 10, alignItems: "center" },
		newContent: {
			borderRadius: 14,
			paddingHorizontal: 12,
			paddingVertical: 6,
			backgroundColor: colors.action,
		},
		newContentText: { fontSize: 12, fontWeight: "600", color: colors.actionText },
		approvals: { gap: 10, marginTop: 12, marginBottom: 12 },
		pendingWrap: { alignItems: "center", paddingBottom: 8 },
		queueWrap: {
			borderTopWidth: 1,
			borderTopColor: colors.border,
			backgroundColor: colors.surface,
			paddingHorizontal: 12,
			paddingTop: 8,
			gap: 6,
		},
		queueTitle: { fontSize: 12, fontWeight: "600", color: colors.textSecondary },
		queueItem: { flexDirection: "row", alignItems: "center", gap: 8 },
		queueBody: { flex: 1, minWidth: 0 },
		queueText: { fontSize: 13, color: colors.text },
		queueMeta: { fontSize: 11, color: colors.textMuted },
		queueAction: { paddingHorizontal: 8, paddingVertical: 6 },
		queueActionText: { fontSize: 12, color: colors.action, fontWeight: "600" },
		queueCancelText: { fontSize: 12, color: colors.textSecondary },
		pendingBarText: {
			borderRadius: 14,
			paddingHorizontal: 12,
			paddingVertical: 6,
			overflow: "hidden",
			backgroundColor: colors.action,
			color: colors.actionText,
			fontSize: 12,
			fontWeight: "600",
		},
		approval: {
			borderWidth: 1,
			borderColor: colors.warningBorder,
			backgroundColor: colors.warningSurface,
			borderRadius: 12,
			padding: 12,
			gap: 8,
		},
		approvalTitle: { fontSize: 14, fontWeight: "700", color: colors.warning },
		approvalAction: { fontSize: 15, fontWeight: "600", color: colors.text },
		approvalMessage: { fontSize: 13, color: colors.textSecondary },
		resources: { gap: 4 },
		resource: {
			fontFamily: "monospace",
			fontSize: 12,
			color: colors.textStrong,
			backgroundColor: colors.surfaceSubtle,
			borderRadius: 6,
			paddingHorizontal: 8,
			paddingVertical: 6,
		},
		approvalButtons: { flexDirection: "row", flexWrap: "wrap", gap: 8, marginTop: 4 },
		input: {
			borderWidth: 1,
			borderColor: colors.inputBorder,
			borderRadius: 8,
			paddingHorizontal: 10,
			paddingVertical: 8,
			fontSize: 14,
			backgroundColor: colors.inputBackground,
			color: colors.text,
		},
		primaryButton: {
			backgroundColor: colors.action,
			borderRadius: 8,
			paddingHorizontal: 14,
			paddingVertical: 10,
			alignItems: "center",
			justifyContent: "center",
		},
		primaryButtonText: { color: colors.actionText, fontWeight: "600" },
		secondaryButton: {
			borderWidth: 1,
			borderColor: colors.borderStrong,
			borderRadius: 8,
			paddingHorizontal: 12,
			paddingVertical: 8,
			alignItems: "center",
		},
		secondaryButtonText: { color: colors.text, fontWeight: "600" },
		rejectButton: {
			borderWidth: 1,
			borderColor: colors.danger,
			borderRadius: 8,
			paddingHorizontal: 12,
			paddingVertical: 8,
			alignItems: "center",
		},
		rejectButtonText: { color: colors.danger, fontWeight: "600" },
		disabled: { opacity: 0.5 },
		backdrop: { flex: 1, backgroundColor: colors.modalBackdrop, justifyContent: "flex-end" },
		sheet: {
			backgroundColor: colors.surface,
			borderTopLeftRadius: 16,
			borderTopRightRadius: 16,
			padding: 16,
			gap: 8,
			maxHeight: "65%",
		},
		sheetTitle: { fontSize: 16, fontWeight: "600", marginBottom: 4, color: colors.text },
		sheetItem: {
			flexDirection: "row",
			alignItems: "center",
			gap: 8,
			borderBottomWidth: 1,
			borderBottomColor: colors.borderSubtle,
		},
		sheetBody: {
			flex: 1,
			flexDirection: "row",
			alignItems: "center",
			justifyContent: "space-between",
			gap: 12,
			paddingVertical: 12,
		},
		sheetArchive: { minWidth: 36, minHeight: 44, alignItems: "center", justifyContent: "center" },
		sheetLabel: { flex: 1, fontSize: 15, color: colors.text },
		sheetLabelActive: { fontWeight: "700", color: colors.accent },
		sheetLabelArchived: { color: colors.textMuted, textDecorationLine: "line-through" },
		sheetTime: { fontSize: 11, color: colors.textMuted },
		sheetLoading: { paddingVertical: 24 },
	});
}
