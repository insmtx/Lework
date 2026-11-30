import { describe, expect, it, vi } from "vitest";

const { alert } = vi.hoisted(() => ({ alert: vi.fn() }));
vi.mock("react-native", () => ({ Alert: { alert } }));

import {
	archiveAccessibilityAction,
	confirmArchiveToggle,
	handleArchiveAccessibilityAction,
} from "./archive-action";

describe("confirmArchiveToggle", () => {
	it("已归档项提供取消归档，确认后回调", () => {
		const onToggle = vi.fn();
		confirmArchiveToggle({ title: "会话 A", archived: true, onToggle });

		const [, , buttons] = alert.mock.calls[0] as [
			string,
			string | undefined,
			{ text: string; onPress?: () => void }[],
		];
		expect(buttons.map((button) => button.text)).toEqual(["取消归档", "取消"]);
		buttons[0].onPress?.();
		expect(onToggle).toHaveBeenCalledOnce();
	});

	it("未归档项提供归档会话", () => {
		confirmArchiveToggle({ title: "会话 B", archived: false, onToggle: vi.fn() });
		const [, , buttons] = alert.mock.calls[1] as [string, string | undefined, { text: string }[]];
		expect(buttons[0].text).toBe("归档会话");
	});

	it("为读屏提供与状态一致的归档操作", () => {
		expect(archiveAccessibilityAction(true)).toEqual({ name: "unarchive", label: "取消归档" });
		expect(archiveAccessibilityAction(false)).toEqual({ name: "archive", label: "归档会话" });
	});

	it("只响应自己声明的读屏操作", () => {
		const onToggle = vi.fn();
		expect(handleArchiveAccessibilityAction(false, "unarchive", onToggle)).toBe(false);
		expect(onToggle).not.toHaveBeenCalled();
		expect(handleArchiveAccessibilityAction(false, "archive", onToggle)).toBe(true);
		expect(onToggle).toHaveBeenCalledOnce();
	});
});
