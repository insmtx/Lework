import type { Schedule } from "@lework/api";
import { router } from "expo-router";
import { useCallback, useMemo } from "react";
import { ScrollView, StyleSheet, Text } from "react-native";

import { sessionRoute } from "../src/config";
import { projectDisplayName } from "../src/projects/model";
import { useProjectSchedules } from "../src/schedules/use-project-schedules";
import type { Theme } from "../src/theme/theme";
import { useThemedStyles } from "../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../src/ui/app-shell-context";
import { SchedulePanel } from "../src/ui/schedule-panel";

/**
 * SchedulesScreen 汇总所有项目的定时计划，「全部功能」菜单的入口。
 *
 * 新建必须落到具体项目，所以这里不提供新建，只做查看、编辑、删除与立即运行。
 */
export default function SchedulesScreen() {
	useScreenTitle("计划任务");
	const styles = useThemedStyles(createStyles);
	const { settings, projects } = useAppShell();
	const schedules = useProjectSchedules(settings, null);

	const projectNames = useMemo(
		() => Object.fromEntries(projects.projects.map((item) => [item.key, projectDisplayName(item)])),
		[projects.projects],
	);
	const onlineByProject = useMemo(() => {
		const map: Record<string, boolean> = {};
		for (const project of projects.projects) {
			map[project.key] = project.nodes.some((node) => node.online);
		}
		return map;
	}, [projects.projects]);
	const onlineOf = useCallback(
		(schedule: Schedule) => onlineByProject[schedule.project_key] ?? false,
		[onlineByProject],
	);
	const openSession = useCallback((nodeID: string, sessionID: string) => {
		router.push(sessionRoute(nodeID, sessionID));
	}, []);

	return (
		<ScrollView style={styles.screen} contentContainerStyle={styles.content}>
			<Text style={styles.hint}>在项目页新建；这里汇总所有项目的计划，可直接运行或编辑。</Text>
			<SchedulePanel
				schedules={schedules}
				onlineOf={onlineOf}
				projectNames={projectNames}
				onOpenSession={openSession}
			/>
		</ScrollView>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		screen: { flex: 1, backgroundColor: colors.background },
		content: { padding: 16, gap: 10 },
		hint: { fontSize: 12, color: colors.textMuted },
	});
}
