import { View } from "react-native";

import { useTheme } from "../theme/use-theme";

/**
 * ArchiveMark 用两个方框拼出归档盒，避免为单个图标引入图标库。
 *
 * 上盖比盒身宽，盒身中间一道短线是抽取口；整组在容器里垂直居中，
 * 否则 16px 的图标会因为自身高度不足而整体偏高。
 * 未归档是描边，归档后填实，与列表里的删除线一起说明状态。
 */
export function ArchiveMark({ archived, size = 16 }: { archived: boolean; size?: number }) {
	const { colors } = useTheme();
	const color = archived ? colors.accent : colors.textSecondary;
	const fill = archived ? colors.accent : "transparent";

	return (
		<View style={{ width: size, height: size, alignItems: "center", justifyContent: "center" }}>
			<View
				style={{
					width: size,
					height: size * 0.26,
					borderWidth: 1.5,
					borderColor: color,
					borderRadius: 2,
					backgroundColor: fill,
				}}
			/>
			<View
				style={{
					width: size * 0.82,
					height: size * 0.56,
					marginTop: 1.5,
					borderWidth: 1.5,
					borderColor: color,
					borderRadius: 2,
					backgroundColor: fill,
					alignItems: "center",
					paddingTop: size * 0.14,
				}}
			>
				<View
					style={{
						width: size * 0.36,
						height: 1.5,
						backgroundColor: archived ? colors.background : color,
					}}
				/>
			</View>
		</View>
	);
}
