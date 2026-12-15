import {
	applyCommandToken,
	applySkillToken,
	type ModelOption,
	type ModelRef,
	parseCommand,
	parseSkillMentions,
} from "@lework/api";
import { router } from "expo-router";
import { ChartColumn } from "lucide-react-native";
import { type ComponentRef, useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
	Alert,
	KeyboardAvoidingView,
	Modal,
	Platform,
	Pressable,
	ScrollView,
	StyleSheet,
	Text,
	TextInput,
	View,
} from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { createClient } from "../src/api/client";
import { type PickedAttachment, pickAttachments } from "../src/composer/attachments";
import { createSecureDraftStore } from "../src/composer/secure-draft";
import { newIdempotencyKey, sendToProject } from "../src/composer/send";
import { SkillCommandSheet } from "../src/composer/skill-command-sheet";
import { sessionRoute } from "../src/config";
import { nodeColorSwatch } from "../src/nodes/colors";
import {
	findProjectForSession,
	nodeCanCreateProject,
	nodeCanCreateSession,
	projectDirectoryOnNode,
	projectDisplayName,
	projectNameError,
	projectsOnNode,
	resolveDefaultProjectSelection,
	resolveSelectionTarget,
	shouldRouteTask,
	type TaskSelection,
} from "../src/projects/model";
import { createSecureTargetStore } from "../src/projects/secure-target";
import { storedTargetSelection } from "../src/projects/target";
import {
	availableEngines,
	type Engine,
	engineLabel,
	hasModelSelection,
} from "../src/session/engine";
import { groupModels, isCurrentModel } from "../src/session/model";
import { isNearBottom } from "../src/session/scroll";
import { nextRecentLimit, recentProjectOptions } from "../src/sessions/select";
import { useCatalog } from "../src/skills/use-catalog";
import type { Theme } from "../src/theme/theme";
import { useTheme, useThemedStyles } from "../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../src/ui/app-shell-context";
import { ComposerBar, ComposerChip } from "../src/ui/composer-bar";
import { BrandSpinner } from "../src/ui/loading";
import { OptionSheet, type OptionSheetAction, type OptionSheetItem } from "../src/ui/option-sheet";
import { SessionRow } from "../src/ui/session-row";
import { DrawerButton } from "../src/ui/top-bar";

// 首页草稿不跟随项目切换：用户还没决定发给谁时，字不能丢。
const HOME_DRAFT_SCOPE = { projectKey: "home", nodeID: "home" };

// 首页先露 5 条最近会话，主动上滑再续 5 条：一次铺满会把输入框挤出屏幕。
const HOME_RECENT_PAGE = 5;

// 「我的目录」在项目弹层里的选项键；用前缀避免和真实项目聚合键冲突。
const INBOX_OPTION_KEY = "__inbox__";
// 新建项目入口与「待建项目」的选项键。
const NEW_PROJECT_OPTION_KEY = "__new_project__";
const PENDING_PROJECT_OPTION_KEY = "__pending_project__";
// 筛选弹层里「全部项目」的选项键；用前缀避免和真实项目聚合键冲突。
const ALL_PROJECTS_OPTION_KEY = "__all_projects__";

/** RouteSheet 是自动判断要求用户确认时的底部弹层。 */
interface RouteSheet {
	decision: "project" | "new";
	directory?: string;
	name: string;
}

/**
 * 首页只做一件事：直接说任务。
 *
 * 没有标题与路径——导航在侧边栏，完整历史在项目页；输入框下方只留几条最近
 * 会话作为继续入口。默认自动挑节点（主节点 → 最近在线）；进入时按账号偏好
 * 定位到默认项目，chip 上的临时选择只在本次停留有效。
 */
export default function HomeScreen() {
	useScreenTitle("新任务");
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	const { settings, settingsLoading, projects, newTaskSeq, recentSessions, sessionState } =
		useAppShell();
	const insets = useSafeAreaInsets();
	const store = useMemo(() => createSecureDraftStore(), []);
	const targetStore = useMemo(() => createSecureTargetStore(), []);
	const inputRef = useRef<ComponentRef<typeof TextInput>>(null);

	// 草稿固定在「首页」scope：切项目或节点都不该让用户刚打的字消失。
	const [draft, setDraft] = useState("");
	const [attachments, setAttachments] = useState<PickedAttachment[]>([]);
	const [sending, setSending] = useState(false);
	// 首页最近会话的露出条数，每次上滑加一页；手势内只加载一次。
	const [recentLimit, setRecentLimit] = useState(HOME_RECENT_PAGE);
	const moreLoadedInGesture = useRef(false);
	const [recentFilterOpen, setRecentFilterOpen] = useState(false);
	const [recentFilterKey, setRecentFilterKey] = useState<string | null>(null);
	// 本机记住上次选择；节点离线或项目消失时由解析函数自动回退。
	const [selection, setSelection] = useState<TaskSelection | null>(null);
	const [settingDefault, setSettingDefault] = useState(false);
	const [engine, setEngine] = useState<Engine>("opencode");
	const [nodeSheetOpen, setNodeSheetOpen] = useState(false);
	const [projectSheetOpen, setProjectSheetOpen] = useState(false);
	const [engineSheetOpen, setEngineSheetOpen] = useState(false);
	// 新建会话的模型：null 表示用引擎默认；切换引擎/项目后重置。
	const [model, setModel] = useState<ModelRef | null>(null);
	const [modelSheetOpen, setModelSheetOpen] = useState(false);
	const [modelOptions, setModelOptions] = useState<ModelOption[]>([]);
	const [modelLoading, setModelLoading] = useState(false);
	const [modelError, setModelError] = useState<string | null>(null);
	const [createOpen, setCreateOpen] = useState(false);
	const [newProjectName, setNewProjectName] = useState("");
	const [creating, setCreating] = useState(false);
	const [createError, setCreateError] = useState<string | null>(null);
	// 自动判断的加载态与确认层；弹层里的创建动作单独计 busy，避免和发送共用。
	const [routing, setRouting] = useState(false);
	const [routeSheet, setRouteSheet] = useState<RouteSheet | null>(null);
	const [routeName, setRouteName] = useState("");
	const [routeError, setRouteError] = useState<string | null>(null);
	const [routeBusy, setRouteBusy] = useState(false);

	// 只把「在线且能新建会话」的节点当成可用目标：离线或旧 agent 不应该
	// 被自动选中，选择器里也置灰。
	const usableNodeIDs = useMemo(
		() => projects.nodes.filter((node) => nodeCanCreateSession(node)).map((node) => node.id),
		[projects.nodes],
	);
	const target = useMemo(
		() =>
			resolveSelectionTarget(
				selection,
				projects.projects,
				projects.dirByNode,
				usableNodeIDs,
				projects.inbox,
			),
		[selection, projects.projects, projects.dirByNode, usableNodeIDs, projects.inbox],
	);

	const activeNode = useMemo(
		() => projects.nodes.find((node) => node.id === target.nodeID) ?? null,
		[projects.nodes, target.nodeID],
	);
	const engineOptions = useMemo(() => availableEngines(activeNode), [activeNode]);
	// 切换节点后旧选择可能不再受支持；发送与展示统一回落到 opencode。
	const effectiveEngine: Engine = engineOptions.includes(engine) ? engine : "opencode";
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

	// 引擎或项目变化后，旧模型可能不属于新目录；清空回落到引擎默认。
	// biome-ignore lint/correctness/useExhaustiveDependencies: 任一会话上下文变化都应恢复默认模型
	useEffect(() => {
		setModel(null);
	}, [effectiveEngine, target.nodeID, target.projectKey, target.directory]);

	// 模型列表实时读节点配置；读取失败只写进弹层，不阻断发送。
	const openModelSheet = useCallback(async () => {
		if (!settings?.sessionToken || !target.nodeID) return;
		setModelSheetOpen(true);
		setModelLoading(true);
		setModelError(null);
		setModelOptions([]);
		try {
			const catalog = await createClient(settings).listNodeModels(
				target.nodeID,
				effectiveEngine,
				target.directory,
			);
			setModelOptions(catalog.models);
		} catch (caught) {
			setModelError(caught instanceof Error ? caught.message : "模型列表读取失败");
		} finally {
			setModelLoading(false);
		}
	}, [settings, target.nodeID, target.directory, effectiveEngine]);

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

	const catalogClient = useMemo(() => (settings ? createClient(settings) : null), [settings]);
	const { catalog } = useCatalog(
		catalogClient,
		target.nodeID ?? "",
		target.directory || undefined,
		effectiveEngine === "opencode",
	);
	const [skillOpen, setSkillOpen] = useState(false);
	const hasCatalog = Boolean(catalog && (catalog.skills.length > 0 || catalog.commands.length > 0));
	const activeProject = useMemo(
		() =>
			target.projectKey
				? (projects.projects.find((project) => project.key === target.projectKey) ?? null)
				: null,
		[projects.projects, target.projectKey],
	);

	const defaultSelection = useMemo(
		() =>
			resolveDefaultProjectSelection(projects.projects, projects.defaultProjectKey, usableNodeIDs),
		[projects.projects, projects.defaultProjectKey, usableNodeIDs],
	);
	const defaultSelectionRef = useRef(defaultSelection);
	defaultSelectionRef.current = defaultSelection;

	// 首次进入等数据就绪后定位：优先恢复本机上次选择，其次默认项目。
	const initialTargetApplied = useRef(false);
	useEffect(() => {
		if (initialTargetApplied.current) return;
		if (settingsLoading || !settings?.sessionToken) return;
		// 节点还没拉回来时先不判定，避免把「未加载」当成「没有可用节点」。
		if (projects.loading || projects.nodes.length === 0) return;
		initialTargetApplied.current = true;
		let cancelled = false;
		void targetStore
			.load()
			.then((stored) => {
				if (cancelled) return;
				const next = storedTargetSelection(stored, usableNodeIDs) ?? defaultSelectionRef.current;
				if (next) setSelection(next);
			})
			.catch(() => {
				if (!cancelled && defaultSelectionRef.current) setSelection(defaultSelectionRef.current);
			});
		return () => {
			cancelled = true;
		};
	}, [
		settingsLoading,
		settings?.sessionToken,
		projects.loading,
		projects.nodes.length,
		usableNodeIDs,
		targetStore,
	]);

	const nodeNameByID = useMemo(
		() => Object.fromEntries(projects.nodes.map((node) => [node.id, node.name || node.id])),
		[projects.nodes],
	);
	const nodeColorByID = useMemo(
		() => Object.fromEntries(projects.nodes.map((node) => [node.id, node.color ?? ""])),
		[projects.nodes],
	);
	const recentRows = useMemo(
		() =>
			recentSessions.map((ref) => {
				const project = findProjectForSession(ref.session, projects.projects, ref.nodeID);
				return {
					key: `${ref.nodeID}:${ref.session.id}`,
					ref,
					projectKey: project ? project.key : null,
					projectName: project ? projectDisplayName(project) : "",
				};
			}),
		[recentSessions, projects.projects],
	);
	const recentProjectItems = useMemo<OptionSheetItem[]>(() => {
		const options = recentProjectOptions(recentRows);
		// 选中项目已不在最近会话里时自动回到「全部」，避免卡在空列表。
		const activeKey =
			recentFilterKey && options.some((item) => item.key === recentFilterKey)
				? recentFilterKey
				: null;
		return [
			{ key: ALL_PROJECTS_OPTION_KEY, label: "全部项目", selected: activeKey === null },
			...options.map((item) => ({
				key: item.key,
				label: item.label,
				selected: item.key === activeKey,
			})),
		];
	}, [recentRows, recentFilterKey]);
	const activeFilterKey = useMemo(() => {
		const selected = recentProjectItems.find(
			(item) => item.selected && item.key !== ALL_PROJECTS_OPTION_KEY,
		);
		return selected ? selected.key : null;
	}, [recentProjectItems]);
	const filteredRecentRows = useMemo(
		() =>
			activeFilterKey ? recentRows.filter((row) => row.projectKey === activeFilterKey) : recentRows,
		[recentRows, activeFilterKey],
	);
	const visibleRecentRows = filteredRecentRows.slice(0, recentLimit);
	const hasMoreRecent = visibleRecentRows.length < filteredRecentRows.length;
	const loadMoreRecent = () =>
		setRecentLimit((limit) => nextRecentLimit(limit, filteredRecentRows.length, HOME_RECENT_PAGE));
	// 换筛选条件后回到第一页，避免沿用上一个项目的露出条数。
	// biome-ignore lint/correctness/useExhaustiveDependencies: 只在筛选键变化时重置页数
	useEffect(() => {
		setRecentLimit(HOME_RECENT_PAGE);
	}, [activeFilterKey]);

	const canPickTarget = !settingsLoading && Boolean(settings?.sessionToken);
	const createRoot = activeNode?.workspace_roots?.[0] ?? "";
	const canCreateProject =
		canPickTarget &&
		target.nodeID !== null &&
		activeNode !== null &&
		createRoot !== "" &&
		nodeCanCreateProject(activeNode);
	const nodeLabel = activeNode ? activeNode.name || activeNode.id : "未选择";
	const projectLabel =
		target.pendingName ?? (activeProject ? projectDisplayName(activeProject) : "我的目录");

	const nodeItems = useMemo<OptionSheetItem[]>(
		() =>
			projects.nodes.map((node) => {
				const usable = nodeCanCreateSession(node);
				return {
					key: node.id,
					label: node.name || node.id,
					detail: projects.dirByNode[node.id],
					status: !node.connected ? "离线" : usable ? "在线" : "不支持新建",
					swatch: nodeColorSwatch(node.color) ?? undefined,
					tone: usable ? "normal" : "muted",
					selected: node.id === target.nodeID,
					disabled: !usable,
				};
			}),
		[projects.nodes, projects.dirByNode, target.nodeID],
	);

	const projectItems = useMemo<OptionSheetItem[]>(() => {
		if (!target.nodeID) return [];
		const inboxDir = projects.dirByNode[target.nodeID] ?? "";
		const items: OptionSheetItem[] = [];
		// 刚创建、OpenCode 还没登记的项目置顶显示，避免选中态在刷新后消失。
		if (target.pendingName) {
			items.push({
				key: PENDING_PROJECT_OPTION_KEY,
				label: target.pendingName,
				detail: target.directory || "刚刚创建",
				selected: true,
			});
		}
		items.push({
			key: INBOX_OPTION_KEY,
			label: "我的目录",
			detail: inboxDir || "没有可用目录",
			selected: target.projectKey === null && !target.pendingName,
			disabled: inboxDir === "",
		});
		for (const project of projectsOnNode(projects.projects, target.nodeID)) {
			items.push({
				key: project.key,
				label: projectDisplayName(project),
				detail: projectDirectoryOnNode(project, target.nodeID),
				selected: target.projectKey === project.key,
				status: project.key === projects.defaultProjectKey ? "默认" : undefined,
			});
		}
		if (canCreateProject) {
			items.push({
				key: NEW_PROJECT_OPTION_KEY,
				label: "＋ 新建项目",
				detail: `在 ${createRoot} 下创建空目录`,
			});
		}
		return items;
	}, [
		projects.projects,
		projects.dirByNode,
		projects.defaultProjectKey,
		target.nodeID,
		target.projectKey,
		target.pendingName,
		target.directory,
		canCreateProject,
		createRoot,
	]);

	const isDefaultProject =
		activeProject !== null && activeProject.key === projects.defaultProjectKey;
	const setActiveProjectAsDefault = useCallback(async () => {
		if (!activeProject || settingDefault) return;
		setSettingDefault(true);
		try {
			await projects.setDefaultProject(activeProject.key);
		} catch (caught) {
			Alert.alert("设置失败", caught instanceof Error ? caught.message : "请稍后重试");
		} finally {
			setSettingDefault(false);
		}
	}, [activeProject, projects.setDefaultProject, settingDefault]);

	const projectSheetAction = useMemo<OptionSheetAction>(() => {
		if (!activeProject) {
			return { label: "设为默认", detail: "先选择一个项目", disabled: true };
		}
		const detail = `进入首页时定位到「${projectDisplayName(activeProject)}」`;
		if (isDefaultProject) {
			return { label: "已设为默认", detail, disabled: true };
		}
		return {
			label: settingDefault ? "保存中…" : "设为默认",
			detail,
			disabled: settingDefault,
			onPress: () => void setActiveProjectAsDefault(),
		};
	}, [activeProject, isDefaultProject, settingDefault, setActiveProjectAsDefault]);

	useEffect(() => {
		let cancelled = false;
		void store
			.load(HOME_DRAFT_SCOPE)
			.then((value) => {
				if (!cancelled) setDraft(value);
			})
			.catch(() => {
				// 读不到草稿不是致命错误：输入框留空即可。
			});
		return () => {
			cancelled = true;
		};
	}, [store]);

	useEffect(() => {
		if (newTaskSeq === 0) return;
		const timer = setTimeout(() => inputRef.current?.focus(), 60);
		return () => clearTimeout(timer);
	}, [newTaskSeq]);

	const changeText = useCallback(
		(text: string) => {
			setDraft(text);
			void store.save(HOME_DRAFT_SCOPE, text).catch(() => {
				// 草稿落盘失败只影响下次恢复，不能阻塞输入。
			});
		},
		[store],
	);

	// 记住本次选择；落盘失败只影响下次恢复，不能阻塞当前操作。
	const rememberTarget = useCallback(
		(nodeID: string | null, projectKey: string | null) => {
			if (!nodeID) return;
			void targetStore.save({ nodeID, projectKey }).catch(() => undefined);
		},
		[targetStore],
	);

	const pickNode = useCallback(
		(nodeID: string) => {
			setNodeSheetOpen(false);
			const currentProjectKey = target.projectKey;
			// 原项目在新电脑上也有时保留，否则回落到那台电脑的「我的目录」。
			const keep =
				currentProjectKey !== null &&
				projectsOnNode(projects.projects, nodeID).some(
					(project) => project.key === currentProjectKey,
				);
			const projectKey = keep ? currentProjectKey : null;
			setSelection({ nodeID, projectKey });
			rememberTarget(nodeID, projectKey);
		},
		[target.projectKey, projects.projects, rememberTarget],
	);

	const pickProject = useCallback(
		(key: string) => {
			setProjectSheetOpen(false);
			if (!target.nodeID) return;
			if (key === NEW_PROJECT_OPTION_KEY) {
				setNewProjectName("");
				setCreateError(null);
				setCreateOpen(true);
				return;
			}
			if (key === PENDING_PROJECT_OPTION_KEY) return;
			const projectKey = key === INBOX_OPTION_KEY ? null : key;
			setSelection({ nodeID: target.nodeID, projectKey });
			rememberTarget(target.nodeID, projectKey);
		},
		[target.nodeID, rememberTarget],
	);

	const closeCreate = useCallback(() => {
		if (creating) return;
		setCreateOpen(false);
		setCreateError(null);
	}, [creating]);

	const createProject = useCallback(async () => {
		const nodeID = target.nodeID;
		const name = newProjectName.trim();
		if (!nodeID) return;
		const invalid = projectNameError(name);
		if (invalid) {
			setCreateError(invalid);
			return;
		}

		setCreating(true);
		setCreateError(null);
		try {
			const created = await projects.createProject(nodeID, name);
			// OpenCode 要等第一条会话才登记项目，先把它作为待建目标选中。
			setSelection({
				nodeID,
				projectKey: null,
				pendingProject: { name, directory: created.canonical },
			});
			// 待建项目还没有聚合键，先记住电脑，下次至少回到同一台机器。
			rememberTarget(nodeID, null);
			setCreateOpen(false);
			setNewProjectName("");
		} catch (caught) {
			setCreateError(caught instanceof Error ? caught.message : "创建失败，请稍后重试");
		} finally {
			setCreating(false);
		}
	}, [target.nodeID, newProjectName, projects, rememberTarget]);

	// sendTo 把当前草稿发到指定目录。返回 false 时草稿与附件都还在，调用方
	// 可以继续重试；新建项目后的发送失败也要靠这个结果保留待建目标。
	const sendTo = useCallback(
		async (directory: string): Promise<boolean> => {
			const raw = draft.trim();
			const command = parseCommand(raw, catalog?.commands ?? []);
			const text = command ? command.rest : raw;
			const nodeID = target.nodeID;
			if (
				!settings?.sessionToken ||
				!nodeID ||
				directory === "" ||
				(!command && text === "" && attachments.length === 0)
			)
				return false;

			setSending(true);
			try {
				const session = await sendToProject(
					createClient(settings),
					nodeID,
					directory,
					text,
					newIdempotencyKey(nodeID, "new"),
					attachments,
					effectiveEngine,
					command?.name,
					model,
					command ? [] : parseSkillMentions(text, catalog?.skills ?? []),
				);
				await store.save(HOME_DRAFT_SCOPE, "");
				setDraft("");
				setAttachments([]);
				projects.refresh();
				router.push(sessionRoute(nodeID, session.id));
				return true;
			} catch (caught) {
				// 发送失败保留草稿与附件：用户重试时不该重新打一遍、重新选一遍。
				Alert.alert("发送失败", caught instanceof Error ? caught.message : "请稍后重试");
				return false;
			} finally {
				setSending(false);
			}
		},
		[settings, target.nodeID, draft, attachments, store, projects, effectiveEngine, model, catalog],
	);

	const send = useCallback(async () => {
		const raw = draft.trim();
		const command = parseCommand(raw, catalog?.commands ?? []);
		const text = command ? command.rest : raw;
		if (
			!settings?.sessionToken ||
			!target.nodeID ||
			target.directory === "" ||
			(!command && text === "" && attachments.length === 0)
		)
			return;

		const needsRoute = shouldRouteTask({
			selection,
			target,
			dirByNode: projects.dirByNode,
			engine: effectiveEngine,
			hasCommand: command !== null,
			text,
		});
		if (!needsRoute) {
			await sendTo(target.directory);
			return;
		}

		setRouting(true);
		try {
			const decision = await createClient(settings).routeTask(
				target.nodeID,
				target.directory,
				text,
			);
			if (decision.target === "project") {
				setRouteSheet({
					decision: "project",
					directory: decision.directory,
					name: decision.name,
				});
			} else if (decision.target === "new") {
				setRouteName(decision.name);
				setRouteError(null);
				setRouteSheet({ decision: "new", name: decision.name });
			} else {
				// 「拿不准」与判断失败都按我的目录发送，用户无感。
				await sendTo(target.directory);
			}
		} catch {
			await sendTo(target.directory);
		} finally {
			setRouting(false);
		}
	}, [
		settings,
		target,
		selection,
		draft,
		attachments.length,
		projects.dirByNode,
		effectiveEngine,
		catalog,
		sendTo,
	]);

	const closeRoute = useCallback(() => {
		if (routeBusy) return;
		setRouteSheet(null);
		setRouteError(null);
	}, [routeBusy]);

	// useRoute=false 表示用户改选「就放我的目录」：直接按原目标发送。
	const confirmRoute = useCallback(
		async (useRoute: boolean) => {
			const sheet = routeSheet;
			const nodeID = target.nodeID;
			if (!sheet || !nodeID) return;

			setRouteBusy(true);
			setRouteError(null);
			try {
				if (!useRoute) {
					setRouteSheet(null);
					await sendTo(target.directory);
					return;
				}
				if (sheet.decision === "project" && sheet.directory) {
					setRouteSheet(null);
					await sendTo(sheet.directory);
					return;
				}

				const name = routeName.trim();
				const invalid = projectNameError(name);
				if (invalid) {
					setRouteError(invalid);
					return;
				}
				let created: { canonical: string };
				try {
					created = await projects.createProject(nodeID, name);
				} catch (caught) {
					setRouteError(caught instanceof Error ? caught.message : "创建失败，请稍后重试");
					return;
				}
				setRouteSheet(null);
				if (!(await sendTo(created.canonical))) {
					// 目录已建好但会话没发出去：记住它，重试不再重复创建。
					setSelection({
						nodeID,
						projectKey: null,
						pendingProject: { name, directory: created.canonical },
					});
					rememberTarget(nodeID, null);
				}
			} finally {
				setRouteBusy(false);
			}
		},
		[routeSheet, routeName, target.nodeID, target.directory, projects, sendTo, rememberTarget],
	);

	const pickFiles = useCallback(async () => {
		const picked = await pickAttachments();
		setAttachments((current) => [...current, ...picked]);
	}, []);

	const removeAttachment = useCallback((index: number) => {
		setAttachments((current) => current.filter((_, i) => i !== index));
	}, []);

	const disabledReason = !settings?.sessionToken
		? "先登录账号"
		: target.reason === "no-dir"
			? "还没有可用的任务目录"
			: target.reason === "no-node"
				? "没有在线节点"
				: undefined;
	const canSend =
		!settingsLoading &&
		disabledReason === undefined &&
		!sending &&
		!routing &&
		(draft.trim() !== "" || attachments.length > 0);

	return (
		<View style={styles.screen}>
			<View style={[styles.header, { paddingTop: insets.top + 4 }]}>
				<DrawerButton />
				<Pressable
					accessibilityRole="button"
					accessibilityLabel="使用量"
					hitSlop={8}
					onPress={() => router.push("/usage")}
					style={styles.usageButton}
				>
					<ChartColumn size={18} color={theme.colors.accent} />
					<Text style={styles.usageButtonText}>使用量</Text>
				</Pressable>
			</View>

			<KeyboardAvoidingView
				style={styles.center}
				behavior={Platform.OS === "ios" ? "padding" : "height"}
			>
				<ScrollView
					contentContainerStyle={styles.centerContent}
					keyboardShouldPersistTaps="handled"
					scrollEventThrottle={16}
					onScrollBeginDrag={() => {
						moreLoadedInGesture.current = false;
					}}
					onScroll={(event) => {
						// 一次上滑只续一页：加载后内容仍贴着底部，不能顺着持续滚动全灌进来。
						if (moreLoadedInGesture.current) return;
						const { contentOffset, contentSize, layoutMeasurement } = event.nativeEvent;
						const nearBottom = isNearBottom({
							offsetY: contentOffset.y,
							contentHeight: contentSize.height,
							viewportHeight: layoutMeasurement.height,
						});
						if (!nearBottom) return;
						moreLoadedInGesture.current = true;
						loadMoreRecent();
					}}
				>
					<View style={styles.card}>
						<ComposerBar>
							<ComposerChip
								label="电脑"
								value={nodeLabel}
								status={activeNode ? (activeNode.connected ? "online" : "offline") : "none"}
								accentColor={nodeColorSwatch(activeNode?.color) ?? undefined}
								disabled={!canPickTarget}
								onPress={() => setNodeSheetOpen(true)}
							/>
							<ComposerChip
								label="项目"
								value={projectLabel}
								disabled={!canPickTarget || target.nodeID === null}
								onPress={() => setProjectSheetOpen(true)}
							/>
							{engineOptions.length > 1 ? (
								<ComposerChip
									label="引擎"
									value={engineLabel(effectiveEngine)}
									disabled={!canPickTarget || engineOptions.length <= 1}
									onPress={() => setEngineSheetOpen(true)}
								/>
							) : null}
							{hasModelSelection(activeNode) ? (
								<ComposerChip
									label="模型"
									value={modelLabel}
									disabled={!canPickTarget || target.nodeID === null}
									onPress={() => void openModelSheet()}
								/>
							) : null}
						</ComposerBar>
						{attachments.length > 0 ? (
							<View style={styles.attachments}>
								{attachments.map((attachment, index) => (
									<View key={`${attachment.name}:${attachment.uri}`} style={styles.attachment}>
										<Text style={styles.attachmentName} numberOfLines={1}>
											{attachment.name}
										</Text>
										<Pressable
											accessibilityLabel={`移除 ${attachment.name}`}
											onPress={() => removeAttachment(index)}
											style={styles.attachmentRemove}
										>
											<Text style={styles.attachmentRemoveText}>×</Text>
										</Pressable>
									</View>
								))}
							</View>
						) : null}
						<TextInput
							ref={inputRef}
							style={styles.input}
							value={draft}
							onChangeText={changeText}
							editable={!settingsLoading && disabledReason === undefined}
							multiline
							placeholder="现在要做什么？"
							placeholderTextColor={theme.colors.placeholder}
							selectionColor={theme.colors.accent}
							textAlignVertical="top"
						/>
						<View style={styles.footer}>
							<Pressable
								disabled={settingsLoading || disabledReason !== undefined}
								onPress={() => void pickFiles()}
								style={[
									styles.attach,
									(settingsLoading || disabledReason !== undefined) && styles.sendDisabled,
								]}
								accessibilityLabel="添加附件"
							>
								<Text style={styles.attachText}>＋</Text>
							</Pressable>
							{hasCatalog ? (
								<Pressable
									disabled={settingsLoading || disabledReason !== undefined}
									onPress={() => setSkillOpen(true)}
									style={[
										styles.attach,
										(settingsLoading || disabledReason !== undefined) && styles.sendDisabled,
									]}
									accessibilityLabel="选择技能或命令"
								>
									<Text style={styles.attachText}>/</Text>
								</Pressable>
							) : null}
							<Text style={styles.reason}>{disabledReason ?? "回车换行"}</Text>
							<Pressable
								disabled={!canSend}
								onPress={() => void send()}
								style={[styles.send, !canSend && styles.sendDisabled]}
							>
								{sending || routing ? (
									<BrandSpinner color={theme.colors.actionText} />
								) : (
									<Text style={styles.sendText}>发送</Text>
								)}
							</Pressable>
						</View>
					</View>

					<SkillCommandSheet
						visible={skillOpen}
						catalog={catalog}
						onPickCommand={(name) =>
							changeText(applyCommandToken(draft, name, catalog?.commands ?? []))
						}
						onPickSkill={(id) => changeText(applySkillToken(draft, id))}
						onClose={() => setSkillOpen(false)}
					/>

					{recentRows.length > 0 ? (
						<View style={styles.recent}>
							<View style={styles.recentHeader}>
								<Text style={styles.recentTitle}>最近会话</Text>
								<Pressable style={styles.recentFilter} onPress={() => setRecentFilterOpen(true)}>
									<Text style={styles.recentFilterText} numberOfLines={1}>
										{recentProjectItems.find((item) => item.selected)?.label ?? "全部项目"}
									</Text>
									<Text style={styles.recentFilterCaret}>▾</Text>
								</Pressable>
							</View>
							{visibleRecentRows.length > 0 ? (
								visibleRecentRows.map(({ key, ref, projectName }) => {
									const archived = projects.isMarkedArchived(ref.nodeID, ref.session.id);
									return (
										<SessionRow
											key={key}
											nodeID={ref.nodeID}
											session={ref.session}
											nodeName={nodeNameByID[ref.nodeID]}
											nodeColor={nodeColorByID[ref.nodeID]}
											projectName={projectName}
											state={sessionState(ref.nodeID, ref.session.id)}
											archived={archived}
											onToggleArchived={() =>
												void projects.setArchived(ref.nodeID, ref.session.id, !archived)
											}
										/>
									);
								})
							) : (
								<Text style={styles.recentEmpty}>该项目暂无最近会话</Text>
							)}
							{hasMoreRecent ? (
								<Pressable
									accessibilityRole="button"
									style={styles.recentMore}
									onPress={loadMoreRecent}
								>
									<Text style={styles.recentMoreText}>加载更多</Text>
								</Pressable>
							) : null}
						</View>
					) : null}

					{!settingsLoading && !settings?.sessionToken ? (
						<Pressable style={styles.link} onPress={() => router.push("/login")}>
							<Text style={styles.linkText}>登录以查看电脑</Text>
						</Pressable>
					) : null}
				</ScrollView>
			</KeyboardAvoidingView>

			<OptionSheet
				visible={nodeSheetOpen}
				title="选择电脑"
				subtitle="任务会发送到这台电脑上"
				items={nodeItems}
				emptyText="还没有关联电脑，先在设置里配对节点。"
				onSelect={pickNode}
				onClose={() => setNodeSheetOpen(false)}
			/>
			<OptionSheet
				visible={projectSheetOpen}
				title="选择项目"
				subtitle={nodeLabel}
				items={projectItems}
				emptyText="这台电脑上还没有目录，先选「我的目录」。"
				footerAction={projectSheetAction}
				onSelect={pickProject}
				onClose={() => setProjectSheetOpen(false)}
			/>
			<OptionSheet
				visible={engineSheetOpen}
				title="选择引擎"
				subtitle={nodeLabel}
				items={engineOptions.map((option) => ({
					key: option,
					label: engineLabel(option),
					selected: option === effectiveEngine,
				}))}
				onSelect={(option) => {
					setEngineSheetOpen(false);
					setEngine(option as Engine);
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
				visible={recentFilterOpen}
				title="按项目筛选"
				items={recentProjectItems}
				onSelect={(key) => {
					setRecentFilterOpen(false);
					setRecentFilterKey(key === ALL_PROJECTS_OPTION_KEY ? null : key);
				}}
				onClose={() => setRecentFilterOpen(false)}
			/>

			<Modal transparent visible={createOpen} animationType="fade" onRequestClose={closeCreate}>
				<View style={styles.modalBackdrop}>
					<Pressable style={StyleSheet.absoluteFill} onPress={closeCreate} />
					<View style={[styles.modalCard, { paddingBottom: Math.max(insets.bottom, 16) }]}>
						<Text style={styles.modalTitle}>新建项目</Text>
						<Text style={styles.modalHint}>
							在 {nodeLabel} 的 {createRoot || "工作目录"} 下创建一个空目录
						</Text>
						<TextInput
							style={styles.modalInput}
							value={newProjectName}
							onChangeText={(text) => {
								setNewProjectName(text);
								setCreateError(null);
							}}
							onSubmitEditing={() => void createProject()}
							autoFocus
							placeholder="项目名，例如 my-app"
							placeholderTextColor={theme.colors.placeholder}
							selectionColor={theme.colors.accent}
						/>
						<Text style={styles.modalPreview}>
							{createRoot}/{newProjectName.trim() || "…"}
						</Text>
						{createError ? <Text style={styles.modalError}>{createError}</Text> : null}
						<View style={styles.modalActions}>
							<Pressable disabled={creating} onPress={closeCreate} style={styles.modalCancel}>
								<Text style={styles.modalCancelText}>取消</Text>
							</Pressable>
							<Pressable
								disabled={creating}
								onPress={() => void createProject()}
								style={[styles.modalConfirm, creating && styles.modalConfirmDisabled]}
							>
								{creating ? (
									<BrandSpinner color={theme.colors.actionText} />
								) : (
									<Text style={styles.modalConfirmText}>创建</Text>
								)}
							</Pressable>
						</View>
					</View>
				</View>
			</Modal>

			<Modal
				transparent
				visible={routeSheet !== null}
				animationType="fade"
				onRequestClose={closeRoute}
			>
				<View style={styles.modalBackdrop}>
					<Pressable style={StyleSheet.absoluteFill} onPress={closeRoute} />
					<View style={[styles.modalCard, { paddingBottom: Math.max(insets.bottom, 16) }]}>
						<Text style={styles.modalTitle}>这个任务放哪？</Text>
						{routeSheet?.decision === "project" ? (
							<>
								<Text style={styles.modalHint}>适合放到已有项目里</Text>
								<Text style={styles.modalPreview}>{routeSheet.directory}</Text>
							</>
						) : (
							<>
								<Text style={styles.modalHint}>新建一个项目，这条任务作为第一条会话</Text>
								<TextInput
									style={styles.modalInput}
									value={routeName}
									onChangeText={(text) => {
										setRouteName(text);
										setRouteError(null);
									}}
									autoFocus
									placeholder="项目名，例如 my-app"
									placeholderTextColor={theme.colors.placeholder}
									selectionColor={theme.colors.accent}
								/>
								<Text style={styles.modalPreview}>
									{createRoot}/{routeName.trim() || "…"}
								</Text>
							</>
						)}
						{routeError ? <Text style={styles.modalError}>{routeError}</Text> : null}
						<View style={styles.modalActions}>
							<Pressable
								disabled={routeBusy}
								onPress={() => void confirmRoute(false)}
								style={styles.modalCancel}
							>
								<Text style={styles.modalCancelText}>就放我的目录</Text>
							</Pressable>
							<Pressable
								disabled={routeBusy}
								onPress={() => void confirmRoute(true)}
								style={[styles.modalConfirm, routeBusy && styles.modalConfirmDisabled]}
							>
								{routeBusy ? (
									<BrandSpinner color={theme.colors.actionText} />
								) : (
									<Text style={styles.modalConfirmText}>
										{routeSheet?.decision === "new"
											? "创建并发送"
											: `继续「${routeSheet?.name ?? ""}」`}
									</Text>
								)}
							</Pressable>
						</View>
					</View>
				</View>
			</Modal>
		</View>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		screen: { flex: 1, backgroundColor: colors.background },
		header: {
			flexDirection: "row",
			alignItems: "center",
			justifyContent: "space-between",
			paddingHorizontal: 8,
			paddingBottom: 8,
			backgroundColor: colors.surface,
			borderBottomWidth: 1,
			borderBottomColor: colors.borderSubtle,
		},
		usageButton: {
			height: 36,
			flexDirection: "row",
			alignItems: "center",
			gap: 4,
			paddingHorizontal: 8,
		},
		usageButtonText: { fontSize: 14, color: colors.accent },
		center: { flex: 1 },
		centerContent: {
			flexGrow: 1,
			justifyContent: "center",
			paddingHorizontal: 20,
			paddingVertical: 32,
		},
		card: {
			borderWidth: 1,
			borderColor: colors.border,
			borderRadius: 20,
			backgroundColor: colors.surfaceMuted,
			padding: 16,
			gap: 12,
		},
		input: {
			minHeight: 96,
			maxHeight: 220,
			fontSize: 18,
			lineHeight: 26,
			color: colors.text,
			padding: 0,
		},
		footer: {
			flexDirection: "row",
			alignItems: "center",
			justifyContent: "space-between",
			gap: 12,
		},
		reason: { flex: 1, fontSize: 12, color: colors.textMuted },
		attachments: { flexDirection: "row", flexWrap: "wrap", gap: 6 },
		attachment: {
			flexDirection: "row",
			alignItems: "center",
			gap: 4,
			maxWidth: 220,
			borderRadius: 10,
			paddingLeft: 8,
			paddingRight: 2,
			paddingVertical: 2,
			backgroundColor: colors.surfaceMuted,
		},
		attachmentName: { flexShrink: 1, fontSize: 12, color: colors.textSecondary },
		attachmentRemove: { paddingHorizontal: 4, paddingVertical: 2 },
		attachmentRemoveText: { fontSize: 14, color: colors.textMuted },
		attach: {
			width: 34,
			height: 34,
			borderRadius: 17,
			alignItems: "center",
			justifyContent: "center",
			backgroundColor: colors.surfaceMuted,
		},
		attachText: { fontSize: 18, lineHeight: 20, color: colors.textSecondary },
		recent: { width: "100%", marginTop: 20, gap: 2 },
		recentHeader: {
			flexDirection: "row",
			alignItems: "center",
			justifyContent: "space-between",
			paddingHorizontal: 4,
		},
		recentFilter: {
			flexDirection: "row",
			alignItems: "center",
			gap: 2,
			paddingVertical: 2,
			flexShrink: 1,
			maxWidth: 220,
		},
		recentFilterText: { flexShrink: 1, fontSize: 12, color: colors.accent },
		recentFilterCaret: { fontSize: 10, color: colors.accent },
		recentMore: { alignItems: "center", paddingVertical: 10 },
		recentMoreText: { fontSize: 12, color: colors.accent },
		recentEmpty: {
			fontSize: 12,
			color: colors.textMuted,
			paddingHorizontal: 4,
			paddingVertical: 8,
		},
		recentTitle: {
			fontSize: 12,
			fontWeight: "600",
			color: colors.textMuted,
			paddingHorizontal: 4,
			paddingBottom: 2,
		},
		send: {
			height: 38,
			minWidth: 72,
			paddingHorizontal: 18,
			borderRadius: 19,
			backgroundColor: colors.action,
			alignItems: "center",
			justifyContent: "center",
		},
		sendDisabled: { opacity: 0.35 },
		sendText: { color: colors.actionText, fontWeight: "600" },
		link: { alignSelf: "center", marginTop: 16, padding: 8 },
		linkText: { fontSize: 14, color: colors.accent },
		modalBackdrop: { flex: 1, backgroundColor: colors.modalBackdrop, justifyContent: "flex-end" },
		modalCard: {
			backgroundColor: colors.surface,
			borderTopLeftRadius: 16,
			borderTopRightRadius: 16,
			padding: 16,
			gap: 10,
		},
		modalTitle: { fontSize: 16, fontWeight: "600", color: colors.text },
		modalHint: { fontSize: 12, color: colors.textSecondary },
		modalInput: {
			borderWidth: 1,
			borderColor: colors.border,
			borderRadius: 10,
			paddingHorizontal: 12,
			paddingVertical: 10,
			fontSize: 16,
			color: colors.text,
			backgroundColor: colors.surfaceMuted,
		},
		modalPreview: { fontSize: 12, color: colors.textMuted },
		modalError: { fontSize: 12, color: colors.danger },
		modalActions: { flexDirection: "row", justifyContent: "flex-end", gap: 12, marginTop: 4 },
		modalCancel: { paddingHorizontal: 16, paddingVertical: 10, borderRadius: 10 },
		modalCancelText: { fontSize: 14, color: colors.textSecondary },
		modalConfirm: {
			minWidth: 80,
			alignItems: "center",
			justifyContent: "center",
			paddingHorizontal: 16,
			paddingVertical: 10,
			borderRadius: 10,
			backgroundColor: colors.action,
		},
		modalConfirmDisabled: { opacity: 0.35 },
		modalConfirmText: { fontSize: 14, color: colors.actionText, fontWeight: "600" },
	});
}
