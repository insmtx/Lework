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

/**
 * archiveAccessibilityAction 让读屏用户也能执行只有长按才能触发的归档。
 *
 * 读屏手势不会产生长按事件，必须把操作声明成 accessibility action。
 */
export function archiveAccessibilityAction(archived: boolean): { name: string; label: string } {
	return {
		name: archived ? "unarchive" : "archive",
		label: archived ? "取消归档" : "归档会话",
	};
}

/** handleArchiveAccessibilityAction 只处理自己声明的 action，返回是否已处理。 */
export function handleArchiveAccessibilityAction(
	archived: boolean,
	actionName: string,
	onToggle: () => void,
): boolean {
	if (actionName !== archiveAccessibilityAction(archived).name) return false;
	onToggle();
	return true;
}
