import { router, useLocalSearchParams } from "expo-router";
import { useMemo } from "react";
import { Text } from "react-native";

import {
	createSettingsStyles,
	SettingsMenuCard,
	SettingsMenuRow,
	SettingsPage,
	SettingsSection,
} from "../../../src/settings/components";
import { useThemedStyles } from "../../../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../../../src/ui/app-shell-context";

/** 电脑设置目录：第一期只有模型与 Provider。 */
export default function NodeSettingsScreen() {
	const params = useLocalSearchParams<{ id?: string | string[] }>();
	const id = useMemo(
		() => (Array.isArray(params.id) ? params.id[0] : params.id) ?? "",
		[params.id],
	);
	const { projects } = useAppShell();
	const node = projects.nodes.find((item) => item.id === id);
	useScreenTitle(node?.name ?? "电脑设置");
	const styles = useThemedStyles(createSettingsStyles);

	return (
		<SettingsPage>
			<SettingsSection title="这台电脑" hint={node ? `${node.os}/${node.arch}` : undefined}>
				<Text style={styles.hint}>{node ? node.name : id}</Text>
			</SettingsSection>
			<SettingsMenuCard>
				<SettingsMenuRow
					label="模型与 Provider"
					value="管理"
					onPress={() => router.push(`/node/${id}/model`)}
					last
				/>
			</SettingsMenuCard>
		</SettingsPage>
	);
}
