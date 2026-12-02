// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	bumpNotificationBadge,
	isNotificationEnabled,
	notifyCompletion,
	resetNotificationBadge,
	setNotificationEnabled,
} from "./notifications";

class FakeNotification {
	static permission: NotificationPermission = "granted";
	static instances: Array<{ title: string; body?: string }> = [];
	constructor(title: string, options?: { body?: string }) {
		FakeNotification.instances.push({ title, body: options?.body });
	}
}

function setHidden(hidden: boolean) {
	Object.defineProperty(document, "hidden", { configurable: true, value: hidden });
}

beforeEach(() => {
	vi.stubGlobal("Notification", FakeNotification);
	FakeNotification.permission = "granted";
	FakeNotification.instances = [];
	window.localStorage.clear();
	document.title = "Lework";
	resetNotificationBadge();
	setHidden(false);
});

afterEach(() => {
	vi.unstubAllGlobals();
	window.localStorage.clear();
	document.title = "";
});

describe("notifyCompletion", () => {
	it("页面不可见、已开启且已授权时通知", () => {
		setHidden(true);
		setNotificationEnabled(true);
		notifyCompletion("任务完成", "会话已结束");
		expect(FakeNotification.instances).toEqual([
			{ title: "任务完成", body: "会话已结束" },
		]);
	});

	it("页面可见时不打扰", () => {
		notifyCompletion("任务完成", "会话已结束");
		expect(FakeNotification.instances).toHaveLength(0);
	});

	it("未授权或关闭开关时不通知", () => {
		setHidden(true);
		FakeNotification.permission = "default";
		notifyCompletion("任务完成");
		expect(FakeNotification.instances).toHaveLength(0);

		FakeNotification.permission = "granted";
		setNotificationEnabled(false);
		notifyCompletion("任务完成");
		expect(FakeNotification.instances).toHaveLength(0);
	});

	it("开关默认关闭，需要用户明确开启", () => {
		expect(isNotificationEnabled()).toBe(false);
		setNotificationEnabled(true);
		expect(isNotificationEnabled()).toBe(true);
	});
});

describe("notification badge", () => {
	it("未授权时也累计角标", () => {
		setHidden(true);
		FakeNotification.permission = "default";
		notifyCompletion("任务完成");

		expect(document.title).toBe("(1) Lework");
		expect(FakeNotification.instances).toHaveLength(0);
	});

	it("累加标题角标并用真实标题复位", () => {
		bumpNotificationBadge();
		expect(document.title).toBe("(1) Lework");
		bumpNotificationBadge();
		expect(document.title).toBe("(2) Lework");

		resetNotificationBadge();
		expect(document.title).toBe("Lework");
	});
});
