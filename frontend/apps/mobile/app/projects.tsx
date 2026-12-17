import type { ProjectSummary } from "@lework/api";
import { filterProjects, type ProjectStatusFilter } from "@lework/api";
import { router } from "expo-router";
import { useMemo, useState } from "react";
import {
	FlatList,
	Pressable,
	RefreshControl,
	StyleSheet,
	Text,
	TextInput,
	View,
} from "react-native";

import { projectRoute } from "../src/config";
import { projectDisplayName } from "../src/projects/model";
import { formatRelativeTime } from "../src/sidebar/model";
import type { Theme } from "../src/theme/theme";
import { useTheme, useThemedStyles } from "../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../src/ui/app-shell-context";
import { LoadingScreen } from "../src/ui/loading";
import { OptionSheet, type OptionSheetItem } from "../src/ui/option-sheet";

const ALL_NODES = "__all__";

const STATUS_OPTIONS: { value: ProjectStatusFilter; label: string }[] = [
	{ value: "all", label: "全部" },
	{ value: "online", label: "在线" },
	{ value: "offline", label: "离线" },
];

function ProjectCard({
	project,
	lastActivityAt,
}: {
	project: ProjectSummary;
	lastActivityAt: number;
}) {
	const styles = useThemedStyles(createStyles);
	const online = project.nodes.some((node) => node.online);
	const activity = project.activity;
	const sessionCount = activity?.session_count ?? 0;
	const activitySummary = [activity?.recent_title?.trim(), formatRelativeTime(activity?.recent_at)]
		.filter(Boolean)
		.join(" · ");

	return (
		<Pressable
			style={[styles.card, !online && styles.cardOffline]}
			onPress={() => router.push(projectRoute(project.key))}
		>
			<View style={styles.nameRow}>
				<Text style={styles.name} numberOfLines={1}>
					{projectDisplayName(project)}
				</Text>
				<Text style={styles.count}>{sessionCount} 个会话</Text>
			</View>
			<Text style={styles.meta} numberOfLines={1}>
				{project.canonical}
			</Text>
			{activitySummary ? (
				<Text style={styles.recent} numberOfLines={2}>
					{activitySummary}
				</Text>
			) : null}
			<Text style={[styles.status, !online && styles.statusOffline]}>
				{!online ? "节点离线" : lastActivityAt ? formatRelativeTime(lastActivityAt) : "暂无会话"}
			</Text>
		</Pressable>
	);
}

/** 项目列表：「我的」已在侧边栏和首页，这里列出其余项目。 */
export default function ProjectsScreen() {
	useScreenTitle("项目");
	const styles = useThemedStyles(createStyles);
	const theme = useTheme();
	const { settings, settingsLoading, projects, groups } = useAppShell();
	const { projects: allProjects, inbox, loading, error, refresh } = projects;
	const [query, setQuery] = useState("");
	const [status, setStatus] = useState<ProjectStatusFilter>("all");
	const [nodeID, setNodeID] = useState<string | null>(null);
	const [nodeSheetOpen, setNodeSheetOpen] = useState(false);

	const rankOf = useMemo(
		() => new Map(groups.map((group, index) => [group.project.key, index])),
		[groups],
	);
	const activityOf = useMemo(
		() => new Map(groups.map((group) => [group.project.key, group.lastActivityAt])),
		[groups],
	);

	// 与抽屉共用同一份排序：groups 已按「组内最新会话时间」排好，直接取
	// 名次即可，不需要在这里重复一遍聚合逻辑。
	const others = useMemo(
		() =>
			allProjects
				.filter((project) => project.key !== inbox.project?.key)
				.sort(
					(left, right) =>
						(rankOf.get(left.key) ?? Number.MAX_SAFE_INTEGER) -
						(rankOf.get(right.key) ?? Number.MAX_SAFE_INTEGER),
				),
		[allProjects, inbox.project?.key, rankOf],
	);
	const visibleProjects = useMemo(
		() => filterProjects(others, { query, status, nodeID }),
		[others, query, status, nodeID],
	);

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

	const nodeItems: OptionSheetItem[] = [
		{ key: ALL_NODES, label: "全部节点", selected: nodeID === null },
		...projects.nodes.map((node) => ({
			key: node.id,
			label: node.name || node.id,
			status: node.connected ? "在线" : "离线",
			selected: node.id === nodeID,
		})),
	];
	const nodeLabel = nodeID
		? (projects.nodes.find((node) => node.id === nodeID)?.name ?? nodeID)
		: "全部节点";
	const hasFilter = query.trim() !== "" || status !== "all" || nodeID !== null;
	const clearFilters = () => {
		setQuery("");
		setStatus("all");
		setNodeID(null);
	};

	const header = (
		<View style={styles.filters}>
			{error ? <Text style={styles.error}>{error}</Text> : null}
			<TextInput
				style={styles.search}
				value={query}
				onChangeText={setQuery}
				placeholder="搜索项目名称、路径或最近会话"
				placeholderTextColor={theme.colors.placeholder}
				selectionColor={theme.colors.accent}
				autoCapitalize="none"
				autoCorrect={false}
				clearButtonMode="while-editing"
			/>
			<View style={styles.chipRow}>
				{STATUS_OPTIONS.map((option) => (
					<Pressable
						key={option.value}
						style={[styles.chip, status === option.value && styles.chipActive]}
						onPress={() => setStatus(option.value)}
					>
						<Text style={[styles.chipText, status === option.value && styles.chipTextActive]}>
							{option.label}
						</Text>
					</Pressable>
				))}
				<Pressable style={styles.chip} onPress={() => setNodeSheetOpen(true)}>
					<Text style={styles.chipText} numberOfLines={1}>
						{nodeLabel}
					</Text>
				</Pressable>
			</View>
		</View>
	);

	return (
		<>
			<FlatList
				contentContainerStyle={styles.list}
				data={visibleProjects}
				keyExtractor={(project) => project.key}
				refreshControl={<RefreshControl refreshing={loading} onRefresh={refresh} />}
				ListHeaderComponent={header}
				renderItem={({ item }) => (
					<ProjectCard project={item} lastActivityAt={activityOf.get(item.key) ?? 0} />
				)}
				ListEmptyComponent={
					<View style={styles.center}>
						<Text style={styles.title}>
							{others.length === 0 ? "还没有其它项目" : "没有匹配的项目"}
						</Text>
						<Text style={styles.hint}>
							{others.length === 0
								? "在「我的」里输入的第一条消息会创建项目。"
								: "换个关键词或筛选条件试试。"}
						</Text>
						{others.length > 0 && hasFilter ? (
							<Pressable style={styles.button} onPress={clearFilters}>
								<Text style={styles.buttonText}>清空筛选</Text>
							</Pressable>
						) : null}
					</View>
				}
			/>
			<OptionSheet
				visible={nodeSheetOpen}
				title="筛选节点"
				items={nodeItems}
				emptyText="还没有节点"
				onSelect={(key) => {
					setNodeID(key === ALL_NODES ? null : key);
					setNodeSheetOpen(false);
				}}
				onClose={() => setNodeSheetOpen(false)}
			/>
		</>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		list: { padding: 16, gap: 10 },
		center: { flex: 1, alignItems: "center", justifyContent: "center", padding: 24, gap: 8 },
		title: { fontSize: 18, fontWeight: "600", color: colors.text },
		hint: { color: colors.textSecondary, textAlign: "center" },
		error: { color: colors.danger, marginBottom: 8 },
		filters: { gap: 10, marginBottom: 4 },
		search: {
			borderWidth: 1,
			borderColor: colors.inputBorder,
			backgroundColor: colors.inputBackground,
			borderRadius: 10,
			paddingHorizontal: 12,
			paddingVertical: 9,
			fontSize: 14,
			color: colors.text,
		},
		chipRow: { flexDirection: "row", flexWrap: "wrap", gap: 8 },
		chip: {
			borderWidth: 1,
			borderColor: colors.border,
			backgroundColor: colors.surface,
			borderRadius: 16,
			paddingHorizontal: 12,
			paddingVertical: 6,
			maxWidth: 160,
		},
		chipActive: {
			borderColor: colors.accent,
			backgroundColor: colors.primarySoft,
		},
		chipText: { fontSize: 13, color: colors.textSecondary },
		chipTextActive: { color: colors.accent, fontWeight: "600" },
		card: {
			borderWidth: 1,
			borderColor: colors.border,
			backgroundColor: colors.surface,
			borderRadius: 12,
			padding: 12,
			gap: 4,
		},
		cardOffline: { opacity: 0.6 },
		nameRow: { flexDirection: "row", alignItems: "center", gap: 8 },
		name: { flex: 1, fontSize: 16, fontWeight: "600", color: colors.text },
		count: { fontSize: 12, color: colors.textSecondary },
		meta: { fontSize: 12, color: colors.textSecondary },
		recent: { fontSize: 13, color: colors.text },
		status: { fontSize: 12, color: colors.success },
		statusOffline: { color: colors.offline },
		button: {
			marginTop: 8,
			backgroundColor: colors.action,
			borderRadius: 8,
			paddingHorizontal: 16,
			paddingVertical: 10,
		},
		buttonText: { color: colors.actionText, fontWeight: "600" },
	});
}
