import { router } from "expo-router";

import {
	SettingsMenuCard,
	SettingsMenuRow,
	SettingsPage,
	SettingsSection,
} from "../src/settings/components";
import { useAppShell, useScreenTitle } from "../src/ui/app-shell-context";

/**
 * MenuScreen 是抽屉「查看全部」打开的全面功能菜单。
 *
 * 抽屉只放高频入口与最近项目；这里汇总全部顶层能力，全部项目在「项目」
 * 的下一级页里，不和功能入口混在一起。
 */
export default function MenuScreen() {
	useScreenTitle("全部功能");
	const { pendingCount, startNewTask } = useAppShell();

	return (
		<SettingsPage>
			<SettingsSection title="功能">
				<SettingsMenuCard>
					<SettingsMenuRow label="新任务" value="直接说任务" onPress={startNewTask} />
					<SettingsMenuRow label="项目" value="全部项目" onPress={() => router.push("/projects")} />
					<SettingsMenuRow
						label="使用量"
						value="运行时长与成本"
						onPress={() => router.push("/usage")}
					/>
					<SettingsMenuRow
						label="待处理"
						value={pendingCount > 0 ? `${pendingCount} 项待处理` : "审批与表单"}
						onPress={() => router.push("/pending")}
					/>
					<SettingsMenuRow
						label="计划任务"
						value="所有项目的定时计划"
						onPress={() => router.push("/schedules")}
					/>
					<SettingsMenuRow
						label="自定义命令"
						value="管理斜杠命令"
						onPress={() => router.push("/commands")}
					/>
					<SettingsMenuRow
						label="我的电脑"
						value="节点与配对"
						onPress={() => router.push("/nodes")}
						last
					/>
				</SettingsMenuCard>
			</SettingsSection>
			<SettingsSection title="更多">
				<SettingsMenuCard>
					<SettingsMenuRow
						label="设置"
						value="提醒、界面与服务器"
						onPress={() => router.push("/settings")}
					/>
					<SettingsMenuRow
						label="账号"
						value="登录与设备"
						onPress={() => router.push("/settings/account")}
						last
					/>
				</SettingsMenuCard>
			</SettingsSection>
		</SettingsPage>
	);
}
