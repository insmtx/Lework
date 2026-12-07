import type { ControlEvent, OverviewNode, SessionState } from "@lework/api";
import { isUnread as computeUnread, watermarkKey } from "@lework/api";
import { router } from "expo-router";
import { type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createClient } from "../api/client";
import { derivedState, isSessionListEvent } from "../events/merge";
import { useOverview } from "../overview/use-overview";
import { useProjects } from "../projects/use-projects";
import { completionAlertFrom } from "../push/completion-alert";
import { ensureNotificationPermission, notifyCompletion } from "../push/register";
import { useReadState } from "../read/use-read-state";
import { sortSessionsByActivity } from "../sessions/select";
import { createSecureSettingsStore } from "../settings/secure-store";
import { clearExpiredSession } from "../settings/session";
import { setSessionExpiredHandler } from "../settings/session-events";
import { useSettings } from "../settings/use-settings";
import { buildSidebarGroups } from "../sidebar/model";
import { useSidebarSessions } from "../sidebar/use-sidebar-sessions";
import { SpeechIndicator } from "../speech/speech-indicator";
import { useThemePreference } from "../theme/theme-context";
import { AppDrawer } from "./app-drawer";
import { AppShellContext, type AppShellValue } from "./app-shell-context";

/**
 * AppShell 持有全 App 共享的连接、项目与侧边栏数据。
 *
 * 放在根布局而不是每个页面：侧边栏是全局导航，页面切换时不能重新拉一遍
 * 项目与会话；同时 SSE 只保留总览和项目两条流，避免每页各开一条。
 */

/** SIDEBAR_REFRESH_DEBOUNCE_MS 把一串会话事件合并成一次列表重拉。 */
const SIDEBAR_REFRESH_DEBOUNCE_MS = 300;

export function AppShell({ children }: { children: ReactNode }) {
	const { settings, loading: settingsLoading, reload: reloadSettings } = useSettings();
	const settingsStore = useMemo(() => createSecureSettingsStore(), []);
	const { preferences } = useThemePreference();

	useEffect(() => {
		// 只在真的持有会话时处理：登录页与服务器校验页也会收到 401，把它们
		// 反复送回登录页会打断用户正在输入的表单。
		if (!settings?.sessionToken) return;
		return setSessionExpiredHandler(() => {
			void clearExpiredSession(settingsStore, settings)
				.catch(() => {
					// 清理失败也要回登录页：留在必然失败的界面上毫无意义。
				})
				.finally(() => {
					reloadSettings();
					router.replace("/login");
				});
		});
	}, [settings, settingsStore, reloadSettings]);

	// 服务端可能已经清理了这台设备的登记（换账号、重建库），本地却还留着旧
	// deviceID：它会让下面“已登记推送就跳过本地提醒”的判断永远为真，结果既
	// 收不到推送也收不到兜底提醒。启动时核对一次，离线则保留原状态。
	useEffect(() => {
		const deviceID = settings?.deviceID;
		if (!settings?.sessionToken || !deviceID) return;
		let cancelled = false;
		void createClient(settings)
			.listDevices()
			.then(async (devices) => {
				if (cancelled || devices.some((device) => device.id === deviceID)) return;
				await settingsStore.save({ ...settings, deviceID: undefined, notifications: false });
				reloadSettings();
			})
			.catch(() => {
				// 离线读不到列表时不改本地状态，下次启动再核对。
			});
		return () => {
			cancelled = true;
		};
	}, [settings, settingsStore, reloadSettings]);

	// 未登录时不能把 settings 交给数据 hook：它们会用空令牌打一串必然 401
	// 的请求，通知器虽然忽略，但登录页会被错误横幅刷屏。
	const sessionSettings = settings?.sessionToken ? settings : null;
	const projects = useProjects(sessionSettings);

	// 完成提醒优先走系统推送，但「已登记」不等于「推送必达」：缺 FCM 凭据、
	// 令牌被服务端清理、系统渠道被关掉都会静默丢包。因此总览流收到完成事件
	// 时本地也发一条，与会话 ID 同名，推送可达时系统会折叠成一条。总览流在
	// 后台保持连接，只要 App 进程还活着，切到后台也能响。
	//
	// Android 13+ 不授权通知就收不到任何东西，而声音默认是开启的；没人去点
	// 推送开关时权限永远停在未授予，提醒会被系统静默丢弃。所以开机补问一次。
	const askedNotificationPermission = useRef(false);
	useEffect(() => {
		if (!preferences.soundEnabled || askedNotificationPermission.current) return;
		askedNotificationPermission.current = true;
		void ensureNotificationPermission();
	}, [preferences.soundEnabled]);

	// 本地提醒只负责让用户看见「跑完了」；是否响铃由通知处理器读取「声音
	// 提醒」开关决定。关掉声音仍要留下横幅，与设置页文案保持一致。
	const overviewNodesRef = useRef<OverviewNode[]>([]);
	const alertCompletion = useCallback((event: ControlEvent) => {
		const node = overviewNodesRef.current.find((candidate) => candidate.node_id === event.node_id);
		const child = node?.sessions.some(
			(session) => session.session_id === event.session_id && session.parent_id,
		);
		// 子会话完成不响：主会话这一轮可能还在跑，提前提醒会误导。
		if (child) return;
		const alert = completionAlertFrom(event);
		if (alert) void notifyCompletion(alert);
	}, []);

	const onlineNodeIDs = useMemo(
		() => projects.nodes.filter((node) => node.connected).map((node) => node.id),
		[projects.nodes],
	);
	const sidebar = useSidebarSessions(sessionSettings, onlineNodeIDs);

	// 会话列表的成员与标题只能靠重拉快照：状态走 overview 增量，列表由事件
	// 驱动刷新。页面不再自己拉列表，否则侧栏与会话页会各拿一份快照。
	const sidebarTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
	useEffect(
		() => () => {
			if (sidebarTimer.current) clearTimeout(sidebarTimer.current);
		},
		[],
	);
	const handleStateEvent = useCallback(
		(event: ControlEvent) => {
			alertCompletion(event);
			if (!isSessionListEvent(event)) return;
			if (sidebarTimer.current) clearTimeout(sidebarTimer.current);
			sidebarTimer.current = setTimeout(() => {
				sidebarTimer.current = null;
				sidebar.refresh();
			}, SIDEBAR_REFRESH_DEBOUNCE_MS);
		},
		[alertCompletion, sidebar.refresh],
	);

	const {
		nodes: overviewNodes,
		loading: overviewLoading,
		error: overviewError,
		refresh: refreshOverview,
	} = useOverview(sessionSettings, handleStateEvent, sidebar.refresh);
	overviewNodesRef.current = overviewNodes;
	const [drawerOpen, setDrawerOpen] = useState(false);
	const [screenTitle, setScreenTitle] = useState("新任务");
	const [newTaskSeq, setNewTaskSeq] = useState(0);

	// 未读水位按「最近可见会话」剪枝：抽屉与项目页用到的键优先保留。
	const visibleReadKeys = useMemo(
		() => sidebar.sessions.map((ref) => watermarkKey(ref.nodeID, ref.session.id)),
		[sidebar.sessions],
	);
	const read = useReadState(sessionSettings, visibleReadKeys);

	// overview 是唯一的执行状态来源：它由服务端事件投影而来，客户端不重建状态机。
	// derivedState 把子会话活动聚合回父会话，避免子代理还在跑时父会话提前 idle。
	const sessionState = useCallback(
		(nodeID: string, sessionID: string): SessionState | undefined =>
			derivedState(
				overviewNodes.find((candidate) => candidate.node_id === nodeID),
				sessionID,
			),
		[overviewNodes],
	);

	const isUnread = useCallback(
		(updatedAt: string | undefined, nodeID: string, sessionID: string) =>
			computeUnread(updatedAt, read.watermarks[watermarkKey(nodeID, sessionID)], Date.now()),
		[read.watermarks],
	);

	const groups = useMemo(
		() =>
			buildSidebarGroups(
				projects.projects,
				sidebar.sessions,
				onlineNodeIDs,
				projects.inbox.project?.key,
				sessionState,
				projects.isArchived,
			),
		[
			projects.projects,
			projects.inbox.project?.key,
			projects.isArchived,
			sidebar.sessions,
			onlineNodeIDs,
			sessionState,
		],
	);

	// 全部会话按活动时间排好，由首页按需分批露出：截断放在这里会让
	// 「上滑加载更多」没有数据可续。归档会话整体排在未归档之后。
	const recentSessions = useMemo(
		() =>
			sortSessionsByActivity(sidebar.sessions, (ref) =>
				projects.isArchived(ref.nodeID, ref.session.id),
			),
		[sidebar.sessions, projects.isArchived],
	);

	const pendingCount = useMemo(
		() =>
			overviewNodes.reduce(
				(total, node) =>
					total +
					node.sessions.reduce(
						(sum, session) => sum + session.pending_permissions + (session.pending_forms ?? 0),
						0,
					) +
					// 离线节点的 global 表单无法立即处理，和审批一样不计入徽标。
					(node.connected ? (node.pending_forms ?? 0) : 0),
				0,
			),
		[overviewNodes],
	);

	const openDrawer = useCallback(() => {
		setDrawerOpen(true);
	}, []);

	const closeDrawer = useCallback(() => setDrawerOpen(false), []);

	const startNewTask = useCallback(() => {
		setDrawerOpen(false);
		setScreenTitle("新任务");
		setNewTaskSeq((value) => value + 1);
		router.navigate("/");
	}, []);

	const value = useMemo<AppShellValue>(
		() => ({
			settings,
			settingsLoading,
			reloadSettings,
			projects,
			pendingCount,
			overviewNodes,
			overviewLoading,
			overviewError,
			refreshOverview,
			sessionState,
			watermarks: read.watermarks,
			markRead: read.markRead,
			isUnread,
			groups,
			recentSessions,
			sidebarLoading: sidebar.loading,
			refreshSessions: sidebar.refresh,
			drawerOpen,
			openDrawer,
			closeDrawer,
			screenTitle,
			setScreenTitle,
			newTaskSeq,
			startNewTask,
		}),
		[
			settings,
			settingsLoading,
			reloadSettings,
			projects,
			pendingCount,
			overviewNodes,
			overviewLoading,
			overviewError,
			refreshOverview,
			sessionState,
			read.watermarks,
			read.markRead,
			isUnread,
			groups,
			recentSessions,
			sidebar.loading,
			sidebar.refresh,
			drawerOpen,
			openDrawer,
			closeDrawer,
			screenTitle,
			newTaskSeq,
			startNewTask,
		],
	);

	return (
		<AppShellContext.Provider value={value}>
			{children}
			<SpeechIndicator />
			<AppDrawer />
		</AppShellContext.Provider>
	);
}
