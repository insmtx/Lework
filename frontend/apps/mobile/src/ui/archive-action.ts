import { Alert } from "react-native";

/**
 * confirmArchiveToggle 用系统操作单承载归档切换。
 *
 * 手机行不再放常驻按钮，长按是唯一入口；沿用节点页已有的 Alert 确认方式，
 * 不引入新的弹层依赖。
 */
export function confirmArchiveToggle(options: {
	title: string;
	archived: boolean;
	onToggle: () => void;
}): void {
	Alert.alert(options.title || "会话", undefined, [
		{ text: options.archived ? "取消归档" : "归档会话", onPress: options.onToggle },
		{ text: "取消", style: "cancel" },
	]);
}
