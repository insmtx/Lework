const NOTIFICATION_KEY = "lework-notify-enabled";
const TITLE_PREFIX = /^\(\d+\) /;
const DEDUPE_WINDOW_MS = 2 * 60_000;
const DEDUPE_LIMIT = 64;

let badge = 0;
const lastNotified = new Map<string, number>();

/** 通知开关默认开启；存储不可用时按开启处理。 */
export function isNotificationEnabled(): boolean {
	if (typeof window === "undefined") return false;
	try {
		return window.localStorage.getItem(NOTIFICATION_KEY) !== "false";
	} catch {
		return true;
	}
}

export function setNotificationEnabled(enabled: boolean): void {
	try {
		window.localStorage.setItem(NOTIFICATION_KEY, enabled ? "true" : "false");
	} catch {
		// 隐私模式下开关只对本次会话生效，不做降级提示。
	}
}

/** supportsNotifications 供设置页决定是否展示开关。 */
export function supportsNotifications(): boolean {
	return typeof window !== "undefined" && "Notification" in window;
}

/**
 * notifyCompletion 在页面不可见时弹一条系统通知。
 *
 * 与提示音相同的去重窗口：节点重投递同一终态不重复提醒。页面在前台时
 * 用户自己能看到结果，不弹通知也不增加角标。
 */
export function notifyCompletion(title: string, body?: string, key?: string): void {
	if (typeof window === "undefined" || !supportsNotifications()) return;
	if (!isNotificationEnabled() || Notification.permission !== "granted") return;
	if (!document.hidden) return;

	const now = Date.now();
	if (key) {
		const last = lastNotified.get(key);
		if (last !== undefined && now - last < DEDUPE_WINDOW_MS) return;
		if (lastNotified.size >= DEDUPE_LIMIT) {
			for (const [seenKey, at] of lastNotified) {
				if (now - at >= DEDUPE_WINDOW_MS) lastNotified.delete(seenKey);
			}
		}
		lastNotified.set(key, now);
	}

	new Notification(title, body ? { body } : undefined);
	bumpNotificationBadge();
}

function baseTitle(): string {
	return document.title.replace(TITLE_PREFIX, "");
}

function syncTitle(): void {
	document.title = badge > 0 ? `(${badge}) ${baseTitle()}` : baseTitle();
}

export function bumpNotificationBadge(): void {
	badge += 1;
	syncTitle();
}

export function resetNotificationBadge(): void {
	if (badge === 0) return;
	badge = 0;
	syncTitle();
}
