const NOTIFICATION_KEY = "lework-notify-enabled";
const TITLE_PREFIX = /^\(\d+\) /;
const DEDUPE_WINDOW_MS = 2 * 60_000;
const DEDUPE_LIMIT = 64;

let badge = 0;
const lastNotified = new Map<string, number>();

/** 通知默认关闭，必须由用户在设置页明确开启并授予权限。 */
export function isNotificationEnabled(): boolean {
	if (typeof window === "undefined") return false;
	try {
		return window.localStorage.getItem(NOTIFICATION_KEY) === "true";
	} catch {
		return false;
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
	if (typeof window === "undefined" || !document.hidden) return;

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

	// 角标不需要权限：没开系统通知时，标题上的未读数量仍然有用。
	bumpNotificationBadge();
	if (!supportsNotifications() || !isNotificationEnabled()) return;
	if (Notification.permission !== "granted") return;

	try {
		new Notification(title, body ? { body } : undefined);
	} catch {
		// 权限可能在检查与构造之间被收回；静默即可，角标已经记过。
	}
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
