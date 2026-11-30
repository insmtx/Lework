import { View } from "react-native";

import { useTheme } from "../theme/use-theme";

/**
 * ArchiveMark 用两个方框拼出归档盒，避免为单个图标引入图标库。
 *
 * 外观对齐控制面用的 Archive 图标：未归档是描边盒，归档后填实、中间露出底色。
 */
export function ArchiveMark({ archived, size = 16 }: { archived: boolean; size?: number }) {
	const { colors } = useTheme();
	const color = archived ? colors.textMuted : colors.textSubtle;
	const fill = archived ? colors.textMuted : "transparent";

	return (
		<View style={{ width: size, height: size, alignItems: "center" }}>
			<View
				style={{
					width: size,
					height: size * 0.32,
					borderWidth: 1.5,
					borderColor: color,
					borderRadius: 1.5,
					backgroundColor: fill,
				}}
			/>
			<View
				style={{
					width: size * 0.85,
					height: size * 0.55,
					marginTop: 1.5,
					borderWidth: 1.5,
					borderColor: color,
					borderRadius: 1.5,
					backgroundColor: fill,
					alignItems: "center",
					justifyContent: "center",
				}}
			>
				<View
					style={{
						width: size * 0.4,
						height: 1.5,
						backgroundColor: archived ? colors.background : color,
					}}
				/>
			</View>
		</View>
	);
}
